package wire

import (
	"errors"
	"fmt"

	"github.com/google/uuid"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"

	domain "github.com/denis-sigma/laboratory-work/internal/domain/trip"
	tripv1 "github.com/denis-sigma/laboratory-work/internal/generated/trip/v1"
)

func UUID(value string) (uuid.UUID, error) {
	if value == "" {
		return uuid.Nil, fmt.Errorf("value is required")
	}
	return uuid.Parse(value)
}

func Coordinates(value *tripv1.Coordinates) (domain.Coordinates, error) {
	if value == nil {
		return domain.Coordinates{}, fmt.Errorf("value is required")
	}
	return domain.Coordinates{Latitude: value.Latitude, Longitude: value.Longitude}, nil
}

func Trip(value domain.Trip) *tripv1.Trip {
	result := &tripv1.Trip{
		Id: value.ID.String(), UserId: value.UserID.String(), DriverId: value.DriverID.String(),
		StartPoint: &tripv1.Coordinates{Latitude: value.StartPoint.Latitude, Longitude: value.StartPoint.Longitude},
		EndPoint:   &tripv1.Coordinates{Latitude: value.EndPoint.Latitude, Longitude: value.EndPoint.Longitude},
		Price:      value.Price,
		StartedAt:  timestamppb.New(value.StartedAt),
	}
	switch value.Status {
	case domain.TripStatusActive:
		result.Status = tripv1.TripStatus_TRIP_STATUS_ACTIVE
	case domain.TripStatusCompleted:
		result.Status = tripv1.TripStatus_TRIP_STATUS_COMPLETED
	}
	if value.FinishedAt != nil {
		result.FinishedAt = timestamppb.New(*value.FinishedAt)
	}
	if value.LastPositionAt != nil {
		result.LastPositionAt = timestamppb.New(*value.LastPositionAt)
	}
	return result
}

func Position(value domain.Position) *tripv1.Position {
	return &tripv1.Position{
		Id: value.ID, TripId: value.TripID.String(),
		Coordinates: &tripv1.Coordinates{Latitude: value.Coordinates.Latitude, Longitude: value.Coordinates.Longitude},
		RecordedAt:  timestamppb.New(value.RecordedAt),
	}
}

func InvalidArgument(field string, err error) error {
	return status.Errorf(codes.InvalidArgument, "%s: %v", field, err)
}

func Error(err error) error {
	// Centralized domain-to-gRPC mapping; transport details do not leak into usecase.
	switch {
	case errors.Is(err, domain.ErrTripNotFound):
		return status.Error(codes.NotFound, "trip not found")
	case errors.Is(err, domain.ErrTripCompleted):
		return status.Error(codes.FailedPrecondition, "trip is already completed")
	case errors.Is(err, domain.ErrDriverBusy):
		return status.Error(codes.AlreadyExists, "driver is busy")
	case errors.Is(err, domain.ErrInvalidPosition):
		return status.Error(codes.InvalidArgument, "invalid position")
	default:
		return status.Error(codes.Internal, "internal error")
	}
}
