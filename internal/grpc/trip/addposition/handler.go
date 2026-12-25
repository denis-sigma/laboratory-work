package addposition

import (
	"context"
	"time"

	"github.com/google/uuid"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	domain "github.com/denis-sigma/laboratory-work/internal/domain/trip"
	tripv1 "github.com/denis-sigma/laboratory-work/internal/generated/trip/v1"
	"github.com/denis-sigma/laboratory-work/internal/grpc/trip/wire"
	usecase "github.com/denis-sigma/laboratory-work/internal/usecase/trip"
)

type Service interface {
	SavePosition(context.Context, usecase.SavePositionInput) (domain.Position, error)
}

type Canceller interface{ Cancel(uuid.UUID) }

func Handle(ctx context.Context, service Service, canceller Canceller, req *tripv1.AddPositionRequest) (*tripv1.Position, error) {
	tripID, err := wire.UUID(req.GetTripId())
	if err != nil {
		return nil, wire.InvalidArgument("trip_id", err)
	}
	coords, err := wire.Coordinates(req.GetCoordinates())
	if err != nil {
		return nil, wire.InvalidArgument("coordinates", err)
	}
	if req.GetRecordedAt() == nil || req.GetRecordedAt().CheckValid() != nil {
		return nil, status.Error(codes.InvalidArgument, "recorded_at is required and must be valid")
	}
	recordedAt := req.GetRecordedAt().AsTime()
	if err := domain.ValidateRecordedAt(recordedAt, time.Now()); err != nil {
		return nil, status.Error(codes.InvalidArgument, err.Error())
	}
	if err := coords.Validate(); err != nil {
		return nil, wire.InvalidArgument("coordinates", err)
	}
	result, err := service.SavePosition(ctx, usecase.SavePositionInput{
		TripID: tripID, Coordinates: coords, RecordedAt: recordedAt,
	})
	if err != nil {
		return nil, wire.Error(err)
	}
	if canceller != nil {
		canceller.Cancel(tripID)
	}
	return wire.Position(result), nil
}
