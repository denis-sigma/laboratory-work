package tripgrpc

import (
	"context"

	"github.com/google/uuid"

	domain "github.com/denis-sigma/laboratory-work/internal/domain/trip"
	tripv1 "github.com/denis-sigma/laboratory-work/internal/generated/trip/v1"
	"github.com/denis-sigma/laboratory-work/internal/grpc/trip/addposition"
	"github.com/denis-sigma/laboratory-work/internal/grpc/trip/createtrip"
	"github.com/denis-sigma/laboratory-work/internal/grpc/trip/finishtrip"
	"github.com/denis-sigma/laboratory-work/internal/grpc/trip/gettrip"
	"github.com/denis-sigma/laboratory-work/internal/grpc/trip/listpositions"
	usecase "github.com/denis-sigma/laboratory-work/internal/usecase/trip"
)

type Service interface {
	Create(context.Context, usecase.CreateTripInput) (domain.Trip, error)
	GetByID(context.Context, uuid.UUID) (domain.Trip, error)
	Finish(context.Context, uuid.UUID) (domain.Trip, error)
	SavePosition(context.Context, usecase.SavePositionInput) (domain.Position, error)
	GetPositions(context.Context, uuid.UUID) ([]domain.Position, error)
}

type PositionCanceller interface{ Cancel(uuid.UUID) }

type Server struct {
	tripv1.UnimplementedTripServiceServer
	service   Service
	canceller PositionCanceller
}

func NewServer(service Service, cancellers ...PositionCanceller) *Server {
	var canceller PositionCanceller
	if len(cancellers) > 0 {
		canceller = cancellers[0]
	}
	return &Server{service: service, canceller: canceller}
}

func (s *Server) CreateTrip(ctx context.Context, req *tripv1.CreateTripRequest) (*tripv1.Trip, error) {
	return createtrip.Handle(ctx, s.service, req)
}

func (s *Server) GetTrip(ctx context.Context, req *tripv1.GetTripRequest) (*tripv1.Trip, error) {
	return gettrip.Handle(ctx, s.service, req)
}

func (s *Server) FinishTrip(ctx context.Context, req *tripv1.FinishTripRequest) (*tripv1.Trip, error) {
	return finishtrip.Handle(ctx, s.service, req)
}

func (s *Server) AddPosition(ctx context.Context, req *tripv1.AddPositionRequest) (*tripv1.Position, error) {
	return addposition.Handle(ctx, s.service, s.canceller, req)
}

func (s *Server) ListPositions(ctx context.Context, req *tripv1.ListPositionsRequest) (*tripv1.ListPositionsResponse, error) {
	return listpositions.Handle(ctx, s.service, req)
}

var _ tripv1.TripServiceServer = (*Server)(nil)
