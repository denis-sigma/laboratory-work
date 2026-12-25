package tripgrpc

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"

	domain "github.com/denis-sigma/laboratory-work/internal/domain/trip"
	tripv1 "github.com/denis-sigma/laboratory-work/internal/generated/trip/v1"
	"github.com/denis-sigma/laboratory-work/internal/grpc/trip/wire"
	usecase "github.com/denis-sigma/laboratory-work/internal/usecase/trip"
)

type fakeService struct {
	trip          domain.Trip
	position      domain.Position
	positions     []domain.Position
	err           error
	createInput   usecase.CreateTripInput
	positionInput usecase.SavePositionInput
}

func (f *fakeService) Create(_ context.Context, input usecase.CreateTripInput) (domain.Trip, error) {
	f.createInput = input
	return f.trip, f.err
}

func (f *fakeService) GetByID(context.Context, uuid.UUID) (domain.Trip, error) { return f.trip, f.err }

func (f *fakeService) Finish(context.Context, uuid.UUID) (domain.Trip, error) { return f.trip, f.err }

func (f *fakeService) SavePosition(_ context.Context, input usecase.SavePositionInput) (domain.Position, error) {
	f.positionInput = input
	return f.position, f.err
}

func (f *fakeService) GetPositions(context.Context, uuid.UUID) ([]domain.Position, error) {
	return f.positions, f.err
}

func TestServerCreateTripConvertsDomainResult(t *testing.T) {
	started := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	service := &fakeService{trip: domain.Trip{
		ID: uuid.New(), UserID: uuid.New(), DriverID: uuid.New(),
		StartPoint: domain.Coordinates{Latitude: 1, Longitude: 2},
		EndPoint:   domain.Coordinates{Latitude: 3, Longitude: 4},
		Price:      1450, Status: domain.TripStatusActive, StartedAt: started,
	}}
	result, err := NewServer(service).CreateTrip(context.Background(), &tripv1.CreateTripRequest{
		UserId: service.trip.UserID.String(), DriverId: service.trip.DriverID.String(),
		StartPoint: &tripv1.Coordinates{Latitude: 1, Longitude: 2},
		EndPoint:   &tripv1.Coordinates{Latitude: 3, Longitude: 4}, Price: 1450,
	})
	if err != nil {
		t.Fatalf("CreateTrip() error = %v", err)
	}
	if result.GetPrice() != 1450 || result.GetStatus() != tripv1.TripStatus_TRIP_STATUS_ACTIVE {
		t.Fatalf("unexpected result: %v", result)
	}
	if !result.GetStartedAt().AsTime().Equal(started) {
		t.Fatalf("started_at was not converted")
	}
	if service.createInput.UserID != service.trip.UserID || service.createInput.DriverID != service.trip.DriverID ||
		service.createInput.StartPoint != service.trip.StartPoint || service.createInput.EndPoint != service.trip.EndPoint ||
		service.createInput.Price != service.trip.Price {
		t.Fatalf("unexpected CreateTrip input: %+v", service.createInput)
	}
}

func TestServerMapsDomainErrors(t *testing.T) {
	cases := []struct {
		name string
		err  error
		code codes.Code
	}{
		{name: "not found", err: domain.ErrTripNotFound, code: codes.NotFound},
		{name: "completed", err: domain.ErrTripCompleted, code: codes.FailedPrecondition},
		{name: "busy", err: domain.ErrDriverBusy, code: codes.AlreadyExists},
		{name: "validation", err: domain.ErrInvalidPosition, code: codes.InvalidArgument},
		{name: "internal", err: errors.New("database failure"), code: codes.Internal},
	}
	for _, invalid := range []bool{false, true} {
		for _, rpc := range tripRPCs(invalid) {
			if invalid {
				t.Run(rpc.name+"/bad request", func(t *testing.T) {
					if err := rpc.call(NewServer(&fakeService{})); status.Code(err) != codes.InvalidArgument {
						t.Fatalf("code = %s, want %s", status.Code(err), codes.InvalidArgument)
					}
				})
				continue
			}
			for _, tt := range cases {
				t.Run(rpc.name+"/"+tt.name, func(t *testing.T) {
					if err := rpc.call(NewServer(&fakeService{err: tt.err})); status.Code(err) != tt.code {
						t.Fatalf("code = %s, want %s", status.Code(err), tt.code)
					}
				})
			}
		}
	}
}

type tripRPCTest struct {
	name string
	call func(*Server) error
}

func tripRPCs(invalid bool) []tripRPCTest {
	ctx := context.Background()
	id := uuid.NewString()
	if invalid {
		id = "bad"
	}
	return []tripRPCTest{
		{"CreateTrip", func(s *Server) error {
			_, err := s.CreateTrip(ctx, &tripv1.CreateTripRequest{UserId: id, DriverId: id, StartPoint: &tripv1.Coordinates{}, EndPoint: &tripv1.Coordinates{}})
			return err
		}},
		{"GetTrip", func(s *Server) error {
			_, err := s.GetTrip(ctx, &tripv1.GetTripRequest{TripId: id})
			return err
		}},
		{"FinishTrip", func(s *Server) error {
			_, err := s.FinishTrip(ctx, &tripv1.FinishTripRequest{TripId: id})
			return err
		}},
		{"AddPosition", func(s *Server) error {
			_, err := s.AddPosition(ctx, &tripv1.AddPositionRequest{TripId: id, Coordinates: &tripv1.Coordinates{}, RecordedAt: timestamppb.New(time.Now())})
			return err
		}},
		{"ListPositions", func(s *Server) error {
			_, err := s.ListPositions(ctx, &tripv1.ListPositionsRequest{TripId: id})
			return err
		}},
	}
}

func TestServerRejectsInvalidRequest(t *testing.T) {
	_, err := NewServer(&fakeService{}).GetTrip(context.Background(), &tripv1.GetTripRequest{TripId: "bad"})
	if status.Code(err) != codes.InvalidArgument {
		t.Fatalf("code = %s", status.Code(err))
	}

	_, err = NewServer(&fakeService{}).CreateTrip(context.Background(), &tripv1.CreateTripRequest{
		UserId: uuid.NewString(), DriverId: uuid.NewString(),
		StartPoint: &tripv1.Coordinates{Latitude: 100}, EndPoint: &tripv1.Coordinates{},
	})
	if status.Code(err) != codes.InvalidArgument {
		t.Fatalf("code = %s", status.Code(err))
	}
}

func TestTimestampConversionHandlesNil(t *testing.T) {
	converted := wire.Trip(domain.Trip{})
	if converted.GetStartedAt() == nil || !converted.GetStartedAt().AsTime().IsZero() ||
		converted.GetFinishedAt() != nil || converted.GetLastPositionAt() != nil {
		t.Fatalf("unexpected zero and optional timestamps: %v", converted)
	}
	at := time.Now().UTC()
	converted = wire.Trip(domain.Trip{FinishedAt: &at, LastPositionAt: &at})
	if !converted.GetFinishedAt().AsTime().Equal(at) || !converted.GetLastPositionAt().AsTime().Equal(at) {
		t.Fatalf("unexpected optional timestamps: %v", converted)
	}
}

func TestServerFinishAddAndListPositions(t *testing.T) {
	tripID := uuid.New()
	recordedAt := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	service := &fakeService{
		trip:      domain.Trip{ID: tripID, Status: domain.TripStatusCompleted},
		position:  domain.Position{ID: 7, TripID: tripID, Coordinates: domain.Coordinates{Latitude: 1, Longitude: 2}, RecordedAt: recordedAt},
		positions: []domain.Position{{ID: 7, TripID: tripID, Coordinates: domain.Coordinates{Latitude: 1, Longitude: 2}, RecordedAt: recordedAt}},
	}
	server := NewServer(service)
	got, err := server.GetTrip(context.Background(), &tripv1.GetTripRequest{TripId: tripID.String()})
	if err != nil || got.GetId() != tripID.String() {
		t.Fatalf("GetTrip() = %v, %v", got, err)
	}

	finished, err := server.FinishTrip(context.Background(), &tripv1.FinishTripRequest{TripId: tripID.String()})
	if err != nil || finished.GetStatus() != tripv1.TripStatus_TRIP_STATUS_COMPLETED {
		t.Fatalf("FinishTrip() = %v, %v", finished, err)
	}

	position, err := server.AddPosition(context.Background(), &tripv1.AddPositionRequest{
		TripId: tripID.String(), Coordinates: &tripv1.Coordinates{Latitude: 1, Longitude: 2}, RecordedAt: timestamppb.New(recordedAt),
	})
	if err != nil || position.GetId() != 7 || position.GetTripId() != tripID.String() ||
		!position.GetRecordedAt().AsTime().Equal(recordedAt) || position.GetCoordinates().GetLatitude() != 1 ||
		position.GetCoordinates().GetLongitude() != 2 {
		t.Fatalf("AddPosition() = %v, %v", position, err)
	}
	if service.positionInput.TripID != tripID || !service.positionInput.RecordedAt.Equal(recordedAt) ||
		service.positionInput.Coordinates != service.position.Coordinates {
		t.Fatalf("unexpected AddPosition input: %+v", service.positionInput)
	}

	listed, err := server.ListPositions(context.Background(), &tripv1.ListPositionsRequest{TripId: tripID.String()})
	if err != nil || len(listed.GetPositions()) != 1 || listed.GetPositions()[0].GetId() != 7 {
		t.Fatalf("ListPositions() = %v, %v", listed, err)
	}
}
