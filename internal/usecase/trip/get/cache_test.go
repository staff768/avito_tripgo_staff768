package get_test

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/google/uuid"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	"go.uber.org/goleak"
	"go.uber.org/mock/gomock"

	"github.com/staff768/avito_tripgo_staff768/internal/config"
	domain "github.com/staff768/avito_tripgo_staff768/internal/domain/trip"
	"github.com/staff768/avito_tripgo_staff768/internal/infra/cache"
	"github.com/staff768/avito_tripgo_staff768/internal/model"
	"github.com/staff768/avito_tripgo_staff768/internal/usecase/trip/get"
)

func TestMain(m *testing.M) { goleak.VerifyTestMain(m) }

func newCache(t *testing.T, shards int) (*cache.Cache, *MocktripRepository, *sdkmetric.ManualReader) {
	t.Helper()
	repo := NewMocktripRepository(gomock.NewController(t))
	reader := sdkmetric.NewManualReader()
	mp := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))
	t.Cleanup(func() {
		if err := mp.Shutdown(context.WithoutCancel(t.Context())); err != nil {
			t.Error(err)
		}
	})
	cached, err := cache.New(repo, config.Cache{Shards: shards, MaxEntries: 2 * shards, TTL: time.Minute}, mp)
	if err != nil {
		t.Fatal(err)
	}
	return cached, repo, reader
}

func TestCacheLRUAndTTL(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cached, repo, _ := newCache(t, 1)
		a, b, c := uuid.New(), uuid.New(), uuid.New()
		for _, id := range []uuid.UUID{a, b, c, b, a, a} {
			repo.EXPECT().GetByID(gomock.Any(), id).Return(model.Trip{ID: id}, nil)
		}
		read := func(ids ...uuid.UUID) {
			t.Helper()
			for _, id := range ids {
				trip, err := cached.GetByID(t.Context(), id)
				if err != nil || trip.ID != id {
					t.Fatalf("trip %v: %v", trip, err)
				}
			}
		}
		read(a, b, a, c, b, a)
		<-time.After(time.Minute)
		read(a, a)
	})
}

func TestCacheCleanup(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cached, repo, reader := newCache(t, 3)
		id := uuid.New()
		repo.EXPECT().GetByID(gomock.Any(), id).Return(model.Trip{ID: id}, nil)
		if _, err := cached.GetByID(t.Context(), id); err != nil {
			t.Fatal(err)
		}
		stop := cached.Start(t.Context(), slog.Default())
		synctest.Wait()
		checkSize(t, reader, 1)
		<-time.After(time.Minute)
		synctest.Wait()
		checkSize(t, reader, 0)
		if err := stop(t.Context()); err != nil {
			t.Fatal(err)
		}
	})
}

func checkSize(t *testing.T, reader *sdkmetric.ManualReader, want int64) {
	t.Helper()
	var rm metricdata.ResourceMetrics
	if err := reader.Collect(t.Context(), &rm); err != nil {
		t.Fatal(err)
	}
	for _, scope := range rm.ScopeMetrics {
		for _, m := range scope.Metrics {
			if m.Name == "tripgo.cache.size" {
				if got := m.Data.(metricdata.Gauge[int64]).DataPoints[0].Value; got != want {
					t.Fatalf("cache size %d, want %d", got, want)
				}
				return
			}
		}
	}
	t.Fatal("no cache size gauge")
}

func TestCacheSingleFlight(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cached, repo, _ := newCache(t, 16)
		lookup := get.New(cached)
		id := uuid.New()
		release := make(chan struct{})
		repo.EXPECT().GetByID(gomock.Any(), id).DoAndReturn(func(context.Context, uuid.UUID) (model.Trip, error) {
			<-release
			return model.Trip{ID: id, Status: domain.StatusActive}, nil
		}).Times(1)
		var group sync.WaitGroup
		for range 100 {
			group.Go(func() {
				trip, err := lookup.Execute(t.Context(), id)
				if err != nil || trip.ID != id || trip.Status != domain.StatusActive {
					t.Errorf("get %v: %v", trip, err)
				}
			})
		}
		synctest.Wait()
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan error, 1)
		go func() { _, err := lookup.Execute(ctx, id); done <- err }()
		synctest.Wait()
		cancel()
		if err := <-done; !errors.Is(err, context.Canceled) {
			t.Fatalf("waiter error: %v", err)
		}
		close(release)
		group.Wait()
	})
}

func TestCacheInvalidationDuringLoad(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cached, repo, _ := newCache(t, 2)
		id := uuid.New()
		release := make(chan struct{})
		repo.EXPECT().GetByID(gomock.Any(), id).DoAndReturn(func(context.Context, uuid.UUID) (model.Trip, error) {
			<-release
			return model.Trip{ID: id, Status: domain.StatusActive}, nil
		})
		at := time.Now()
		repo.EXPECT().GetByID(gomock.Any(), id).Return(model.Trip{ID: id, Status: domain.StatusCompleted, FinishedAt: &at}, nil)
		go func() {
			if _, err := cached.GetByID(t.Context(), id); err != nil {
				t.Error(err)
			}
		}()
		synctest.Wait()
		cached.Invalidate(id)
		current, err := cached.GetByID(t.Context(), id)
		if err != nil || current.FinishedAt == nil {
			t.Fatalf("current trip %v: %v", current, err)
		}
		*current.FinishedAt = time.Time{}
		close(release)
		synctest.Wait()
		got, err := cached.GetByID(t.Context(), id)
		if err != nil || got.Status != domain.StatusCompleted || got.FinishedAt == nil || got.FinishedAt.IsZero() {
			t.Fatalf("stale trip %v: %v", got, err)
		}
	})
}

func TestCacheInvalidationAndErrors(t *testing.T) {
	cached, repo, _ := newCache(t, 2)
	id := uuid.New()
	repo.EXPECT().GetByID(gomock.Any(), id).Return(model.Trip{}, domain.ErrTripNotFound)
	repo.EXPECT().GetByID(gomock.Any(), id).Return(model.Trip{ID: id, Status: domain.StatusActive}, nil)
	repo.EXPECT().GetByID(gomock.Any(), id).Return(model.Trip{ID: id, Status: domain.StatusCompleted}, nil)
	if _, err := cached.GetByID(t.Context(), id); !errors.Is(err, domain.ErrTripNotFound) {
		t.Fatalf("error %v", err)
	}
	if trip, err := cached.GetByID(t.Context(), id); err != nil || trip.Status != domain.StatusActive {
		t.Fatalf("trip %v: %v", trip, err)
	}
	cached.Invalidate(id)
	if trip, err := cached.GetByID(t.Context(), id); err != nil || trip.Status != domain.StatusCompleted {
		t.Fatalf("trip %v: %v", trip, err)
	}
}
