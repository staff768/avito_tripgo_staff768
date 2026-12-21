package container

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/twmb/franz-go/pkg/kgo"
	"google.golang.org/grpc"
	grpchealth "google.golang.org/grpc/health"
	healthv1 "google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/grpc/reflection"

	"github.com/staff768/avito_tripgo_staff768/internal/config"
	"github.com/staff768/avito_tripgo_staff768/internal/consumer/tripcommands"
	"github.com/staff768/avito_tripgo_staff768/internal/gateway/push"
	tripv1 "github.com/staff768/avito_tripgo_staff768/internal/generated/trip/v1"
	grpcmiddleware "github.com/staff768/avito_tripgo_staff768/internal/grpc/middleware"
	grpctrip "github.com/staff768/avito_tripgo_staff768/internal/grpc/trip"
	"github.com/staff768/avito_tripgo_staff768/internal/grpc/trip/addposition"
	grpccreate "github.com/staff768/avito_tripgo_staff768/internal/grpc/trip/create"
	grpcfinish "github.com/staff768/avito_tripgo_staff768/internal/grpc/trip/finish"
	grpcget "github.com/staff768/avito_tripgo_staff768/internal/grpc/trip/get"
	"github.com/staff768/avito_tripgo_staff768/internal/grpc/trip/listpositions"
	"github.com/staff768/avito_tripgo_staff768/internal/grpc/trip/watchpositions"
	transport "github.com/staff768/avito_tripgo_staff768/internal/http"
	"github.com/staff768/avito_tripgo_staff768/internal/http/health"
	"github.com/staff768/avito_tripgo_staff768/internal/http/middleware"
	createhttp "github.com/staff768/avito_tripgo_staff768/internal/http/trip/create"
	finishhttp "github.com/staff768/avito_tripgo_staff768/internal/http/trip/finish"
	gethttp "github.com/staff768/avito_tripgo_staff768/internal/http/trip/get"
	positionhttp "github.com/staff768/avito_tripgo_staff768/internal/http/trip/positions"
	"github.com/staff768/avito_tripgo_staff768/internal/infra/cache"
	"github.com/staff768/avito_tripgo_staff768/internal/infra/clock"
	"github.com/staff768/avito_tripgo_staff768/internal/infra/kafka"
	"github.com/staff768/avito_tripgo_staff768/internal/infra/postgres"
	"github.com/staff768/avito_tripgo_staff768/internal/infra/postgres/transaction"
	"github.com/staff768/avito_tripgo_staff768/internal/infra/retry"
	"github.com/staff768/avito_tripgo_staff768/internal/infra/telemetry"
	repository "github.com/staff768/avito_tripgo_staff768/internal/repository/trip"
	"github.com/staff768/avito_tripgo_staff768/internal/server"
	"github.com/staff768/avito_tripgo_staff768/internal/usecase/trip/create"
	"github.com/staff768/avito_tripgo_staff768/internal/usecase/trip/finish"
	"github.com/staff768/avito_tripgo_staff768/internal/usecase/trip/get"
	positionusecase "github.com/staff768/avito_tripgo_staff768/internal/usecase/trip/positions"
	positionworker "github.com/staff768/avito_tripgo_staff768/internal/worker/positions"
)

type Container struct {
	stopCache     func(context.Context) error
	Server        *http.Server
	GRPC          *grpc.Server
	Logger        *slog.Logger
	health        *grpchealth.Server
	pool          *pgxpool.Pool
	telemetry     *telemetry.Telemetry
	positions     *positionworker.Pool
	push          *push.Gateway
	producer      *kgo.Client
	consumer      *kafka.Consumer
	subscriptions *positionusecase.Subscriptions
}

const positionStreamBuffer = 16

func New(ctx context.Context, cfg *config.Config) (_ *Container, resultErr error) {
	var level slog.Level
	if err := level.UnmarshalText([]byte(cfg.LogLevel)); err != nil {
		return nil, err
	}
	logger := telemetry.NewLogger(os.Stdout, level, cfg.OTelServiceName)
	signals, err := telemetry.New(ctx, cfg, logger)
	if err != nil {
		return nil, err
	}
	defer func() {
		if resultErr != nil {
			resultErr = errors.Join(resultErr, signals.Shutdown(ctx))
		}
	}()
	tracer, err := postgres.NewTracer(signals.Tracer, signals.Meter)
	if err != nil {
		return nil, err
	}
	connectCtx, cancel := context.WithTimeout(ctx, cfg.DatabaseConnectTimeout)
	defer cancel()
	pool, err := postgres.NewPool(connectCtx, cfg, tracer)
	if err != nil {
		return nil, err
	}
	defer func() {
		if resultErr != nil {
			pool.Close()
		}
	}()
	if err := pool.Ping(connectCtx); err != nil {
		return nil, fmt.Errorf("ping database: %w", err)
	}
	tx := transaction.New(pool, cfg.DatabaseQueryTimeout)
	trips := repository.NewTripRepository(tx, cfg.DatabaseQueryTimeout)
	history := repository.NewTripStatusHistoryRepository(tx, cfg.DatabaseQueryTimeout)
	if err := signals.RegisterActiveTrips(trips); err != nil {
		return nil, err
	}
	cached, err := cache.New(trips, cfg.Cache, signals.Meter)
	if err != nil {
		return nil, err
	}
	retries, err := retry.New(cfg.Retry, logger, signals.Meter)
	if err != nil {
		return nil, err
	}
	createUC := create.New(tx, cached, trips, history, clock.Clock{}, signals, logger)
	getUC := get.New(cached)
	stack, err := middleware.New(logger, signals.Tracer, signals.Meter, signals.Propagator)
	if err != nil {
		return nil, err
	}
	rpcStack, err := grpcmiddleware.New(logger, signals.Tracer, signals.Meter, signals.Propagator)
	if err != nil {
		return nil, err
	}
	pushClient, err := push.New(cfg, retries, signals.Tracer, signals.Meter, signals.Propagator)
	if err != nil {
		return nil, err
	}
	defer func() {
		if resultErr != nil {
			resultErr = errors.Join(resultErr, pushClient.Close())
		}
	}()
	positions, err := positionworker.New(positionworker.Config{
		StaleAfter: cfg.PositionStaleAfter, PushTimeout: cfg.PushRequestTimeout,
		Workers: cfg.PositionWorkers, QueueSize: cfg.PositionQueueSize, BatchSize: cfg.PositionScanBatchSize,
	}, trips, pushClient, logger, signals.Tracer, signals.Meter)
	if err != nil {
		return nil, err
	}
	subscriptions := positionusecase.NewSubscriptions(positionStreamBuffer)
	positionUC := positionusecase.WithSubscriptions(positionusecase.New(tx, cached, trips, positions, signals, clock.Clock{}), getUC, subscriptions)
	producer, err := kafka.NewProducer(cfg.BrokerBrokers, cfg.BrokerRequestTimeout)
	if err != nil {
		return nil, fmt.Errorf("create Kafka producer: %w", err)
	}
	defer func() {
		if resultErr != nil {
			producer.Close()
		}
	}()
	publisher, err := kafka.NewPublisher(producer, retries, cfg.TripEventsTopic, cfg.BrokerRequestTimeout, logger, signals.Tracer, signals.Meter)
	if err != nil {
		return nil, err
	}
	if err := kafka.RegisterLag(signals.Meter, producer, cfg.ConsumerGroup, cfg.TripCommandsTopic, cfg.BrokerRequestTimeout); err != nil {
		return nil, fmt.Errorf("register consumer lag: %w", err)
	}
	finishUC := finish.PublishAfter(finish.New(tx, cached, trips, history, clock.Clock{}, signals, logger), publisher, subscriptions)
	router := transport.New(createhttp.New(createUC, logger), gethttp.New(getUC, logger), finishhttp.New(finishUC, logger),
		health.New(pool, cfg.DatabaseQueryTimeout, logger), positionhttp.New(positionUC, logger), logger)

	rpcServer := grpc.NewServer(rpcStack...)
	tripv1.RegisterTripServiceServer(rpcServer, &grpctrip.Server{
		RPCCreate: grpccreate.New(createUC), RPCGet: grpcget.New(getUC), RPCFinish: grpcfinish.New(finishUC),
		RPCAddPosition: addposition.New(positionUC), RPCListPositions: listpositions.New(positionUC),
		RPCWatchPositions: watchpositions.New(positionUC),
	})
	rpcHealth := grpchealth.NewServer()
	rpcHealth.SetServingStatus(tripv1.TripService_ServiceDesc.ServiceName, healthv1.HealthCheckResponse_SERVING)
	healthv1.RegisterHealthServer(rpcServer, rpcHealth)
	reflection.Register(rpcServer)

	commandUC := create.NewCommandUsecase(createUC, repository.NewInbox(tx, cfg.DatabaseQueryTimeout))
	commandHandler, err := tripcommands.New(commandUC, publisher, cfg.TripCommandsDLQTopic, logger, signals.Tracer, signals.Meter)
	if err != nil {
		return nil, err
	}
	consumer, err := kafka.NewConsumer(cfg.BrokerBrokers, cfg.ConsumerGroup, cfg.TripCommandsTopic, cfg.BrokerRequestTimeout, commandHandler, logger)
	if err != nil {
		return nil, err
	}
	stopCache := cached.Start(context.WithoutCancel(ctx), logger)
	consumer.Start(context.WithoutCancel(ctx))
	positions.Start(context.WithoutCancel(ctx), positionworker.NewTicker(cfg.PositionCheckInterval))
	return &Container{
		Server: server.New(cfg, stack.Wrap(router)), GRPC: rpcServer, Logger: logger, health: rpcHealth,
		stopCache: stopCache, pool: pool, telemetry: signals, positions: positions, push: pushClient, producer: producer, consumer: consumer, subscriptions: subscriptions,
	}, nil
}

func (c *Container) Close(ctx context.Context) error {
	shutdownErr := c.shutdownTransports(ctx)
	consumerDone := make(chan error, 1)
	go func() { consumerDone <- c.consumer.Shutdown(ctx) }()
	positionsErr := c.positions.Shutdown(ctx)
	backgroundErr := errors.Join(positionsErr, <-consumerDone, c.stopCache(ctx))
	pushErr := c.push.Close()
	telemetryErr := c.telemetry.Shutdown(ctx)
	c.producer.Close()
	err := errors.Join(shutdownErr, backgroundErr, pushErr, telemetryErr)
	closed := make(chan struct{})
	go func() { c.pool.Close(); close(closed) }()
	select {
	case <-closed:
	case <-ctx.Done():
		return errors.Join(err, ctx.Err())
	}
	return err
}

func (c *Container) shutdownTransports(ctx context.Context) error {
	c.health.Shutdown()
	c.subscriptions.Close()
	stopped := make(chan struct{})
	go func() {
		c.GRPC.GracefulStop()
		close(stopped)
	}()
	err := c.Server.Shutdown(ctx)
	if err != nil {
		err = errors.Join(err, c.Server.Close())
	}
	select {
	case <-stopped:
		return err
	case <-ctx.Done():
		return errors.Join(err, ctx.Err())
	}
}
