package createtrip

import (
	"context"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	domain "github.com/denis-sigma/laboratory-work/internal/domain/trip"
	tripv1 "github.com/denis-sigma/laboratory-work/internal/generated/trip/v1"
	"github.com/denis-sigma/laboratory-work/internal/grpc/trip/wire"
	usecase "github.com/denis-sigma/laboratory-work/internal/usecase/trip"
)

type Service interface {
	Create(context.Context, usecase.CreateTripInput) (domain.Trip, error)
}

func Handle(ctx context.Context, service Service, req *tripv1.CreateTripRequest) (*tripv1.Trip, error) {
	userID, err := wire.UUID(req.GetUserId())
	if err != nil {
		return nil, wire.InvalidArgument("user_id", err)
	}
	driverID, err := wire.UUID(req.GetDriverId())
	if err != nil {
		return nil, wire.InvalidArgument("driver_id", err)
	}
	start, err := wire.Coordinates(req.GetStartPoint())
	if err != nil {
		return nil, wire.InvalidArgument("start_point", err)
	}
	end, err := wire.Coordinates(req.GetEndPoint())
	if err != nil {
		return nil, wire.InvalidArgument("end_point", err)
	}
	input := usecase.CreateTripInput{
		UserID: userID, DriverID: driverID,
		StartPoint: start, EndPoint: end, Price: req.GetPrice(),
	}
	if err := input.Validate(); err != nil {
		return nil, status.Error(codes.InvalidArgument, err.Error())
	}
	result, err := service.Create(ctx, input)
	if err != nil {
		return nil, wire.Error(err)
	}
	return wire.Trip(result), nil
}
