package trip

import (
	tripv1 "github.com/staff768/avito_tripgo_staff768/internal/generated/trip/v1"
	"github.com/staff768/avito_tripgo_staff768/internal/grpc/trip/addposition"
	"github.com/staff768/avito_tripgo_staff768/internal/grpc/trip/create"
	"github.com/staff768/avito_tripgo_staff768/internal/grpc/trip/finish"
	"github.com/staff768/avito_tripgo_staff768/internal/grpc/trip/get"
	"github.com/staff768/avito_tripgo_staff768/internal/grpc/trip/listpositions"
	"github.com/staff768/avito_tripgo_staff768/internal/grpc/trip/watchpositions"
)

type (
	RPCCreate         = create.Handler
	RPCGet            = get.Handler
	RPCFinish         = finish.Handler
	RPCAddPosition    = addposition.Handler
	RPCListPositions  = listpositions.Handler
	RPCWatchPositions = watchpositions.Handler
)

type Server struct {
	tripv1.UnsafeTripServiceServer
	*RPCCreate
	*RPCGet
	*RPCFinish
	*RPCAddPosition
	*RPCListPositions
	*RPCWatchPositions
}
