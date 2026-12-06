package finishtrip

import (
	"context"

	"github.com/google/uuid"

	domain "github.com/denis-sigma/laboratory-work/internal/domain/trip"
	tripv1 "github.com/denis-sigma/laboratory-work/internal/generated/trip/v1"
	"github.com/denis-sigma/laboratory-work/internal/grpc/trip/wire"
)

type Service interface {
	Finish(context.Context, uuid.UUID) (domain.Trip, error)
}

func Handle(ctx context.Context, service Service, req *tripv1.FinishTripRequest) (*tripv1.Trip, error) {
	id, err := wire.UUID(req.GetTripId())
	if err != nil {
		return nil, wire.InvalidArgument("trip_id", err)
	}
	result, err := service.Finish(ctx, id)
	if err != nil {
		return nil, wire.Error(err)
	}
	return wire.Trip(result), nil
}
