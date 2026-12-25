package listpositions

import (
	"context"

	"github.com/google/uuid"

	domain "github.com/denis-sigma/laboratory-work/internal/domain/trip"
	tripv1 "github.com/denis-sigma/laboratory-work/internal/generated/trip/v1"
	"github.com/denis-sigma/laboratory-work/internal/grpc/trip/wire"
)

type Service interface {
	GetPositions(context.Context, uuid.UUID) ([]domain.Position, error)
}

func Handle(ctx context.Context, service Service, req *tripv1.ListPositionsRequest) (*tripv1.ListPositionsResponse, error) {
	id, err := wire.UUID(req.GetTripId())
	if err != nil {
		return nil, wire.InvalidArgument("trip_id", err)
	}
	positions, err := service.GetPositions(ctx, id)
	if err != nil {
		return nil, wire.Error(err)
	}
	result := &tripv1.ListPositionsResponse{Positions: make([]*tripv1.Position, 0, len(positions))}
	for _, position := range positions {
		result.Positions = append(result.Positions, wire.Position(position))
	}
	return result, nil
}
