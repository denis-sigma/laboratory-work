package watchpositions

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	domain "github.com/denis-sigma/laboratory-work/internal/domain/trip"
	tripv1 "github.com/denis-sigma/laboratory-work/internal/generated/trip/v1"
	"github.com/denis-sigma/laboratory-work/internal/grpc/trip/wire"
)

type Service interface {
	GetByID(context.Context, uuid.UUID) (domain.Trip, error)
}

type Stream interface {
	Context() context.Context
	SendHeader(metadata.MD) error
	Send(*tripv1.Position) error
}

func Handle(service Service, hub *Hub, req *tripv1.WatchTripPositionsRequest, stream Stream) error {
	id, err := wire.UUID(req.GetTripId())
	if err != nil {
		return wire.InvalidArgument("trip_id", err)
	}
	ctx := stream.Context()
	// Register first so Finish cannot slip between checking status and subscribing.
	sub := hub.subscribe(id)
	defer hub.unsubscribe(id, sub)
	select {
	case <-sub.done:
		return nil
	default:
	}
	trip, err := service.GetByID(ctx, id)
	if err != nil {
		return wire.Error(err)
	}
	if trip.Status != domain.TripStatusActive {
		return wire.Error(domain.ErrTripCompleted)
	}
	if err := stream.SendHeader(metadata.MD{}); err != nil {
		return err
	}

	// Send can block on HTTP/2 flow control. Returning from the RPC closes the
	// transport stream and unblocks the sender even if the client stopped reading.
	sent := make(chan error, 1)
	go func() { sent <- sendPositions(ctx, stream, sub) }()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-sub.done:
		return watchError(sub.err)
	case err := <-sent:
		return watchError(err)
	}
}

func watchError(err error) error {
	if errors.Is(err, errSlowSubscriber) {
		return status.Error(codes.ResourceExhausted, err.Error())
	}
	return err
}

func sendPositions(ctx context.Context, stream Stream, sub *subscription) error {
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-sub.done:
			return sub.err
		case point := <-sub.positions:
			select {
			case <-sub.done:
				return sub.err
			default:
			}
			if err := stream.Send(wire.Position(point)); err != nil {
				return err
			}
		}
	}
}
