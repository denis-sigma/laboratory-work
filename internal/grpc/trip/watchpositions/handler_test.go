package watchpositions

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"go.uber.org/goleak"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	domain "github.com/denis-sigma/laboratory-work/internal/domain/trip"
	tripv1 "github.com/denis-sigma/laboratory-work/internal/generated/trip/v1"
)

func TestMain(m *testing.M) { goleak.VerifyTestMain(m) }

type watchService struct{}

func (watchService) GetByID(context.Context, uuid.UUID) (domain.Trip, error) {
	return domain.Trip{Status: domain.TripStatusActive}, nil
}

type testStream struct {
	ctx   context.Context
	ready chan struct{}
	send  func(*tripv1.Position) error
}

func (s *testStream) Context() context.Context      { return s.ctx }
func (s *testStream) Send(p *tripv1.Position) error { return s.send(p) }
func (s *testStream) SendHeader(metadata.MD) error {
	close(s.ready)
	return nil
}

func launchWatch(t *testing.T, ctx context.Context, hub *Hub, id uuid.UUID, send func(context.Context, *tripv1.Position) error) <-chan error {
	t.Helper()
	streamCtx, cancel := context.WithCancel(ctx)
	t.Cleanup(cancel)
	stream := &testStream{ctx: streamCtx, ready: make(chan struct{}), send: func(p *tripv1.Position) error {
		return send(streamCtx, p)
	}}
	done := make(chan error, 1)
	go func() {
		defer cancel() // The gRPC transport cancels the stream when the RPC returns.
		done <- Handle(watchService{}, hub, &tripv1.WatchTripPositionsRequest{TripId: id.String()}, stream)
	}()
	await(t, ctx, stream.ready)
	return done
}

func await[T any](t *testing.T, ctx context.Context, ch <-chan T) T {
	t.Helper()
	select {
	case v := <-ch:
		return v
	case <-ctx.Done():
		t.Fatal(ctx.Err())
		var zero T
		return zero
	}
}

func TestWatchBroadcastAndFinish(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	hub, id := NewHub(2), uuid.New()
	first, second := make(chan int64, 1), make(chan int64, 1)
	finished1 := launchWatch(t, ctx, hub, id, func(_ context.Context, p *tripv1.Position) error {
		first <- p.GetId()
		return nil
	})
	finished2 := launchWatch(t, ctx, hub, id, func(_ context.Context, p *tripv1.Position) error {
		second <- p.GetId()
		return nil
	})
	hub.PublishPosition(domain.Position{ID: 1, TripID: id})
	if await(t, ctx, first) != 1 || await(t, ctx, second) != 1 {
		t.Fatal("position was not delivered to both streams")
	}
	hub.FinishTrip(id)
	if err := errors.Join(await(t, ctx, finished1), await(t, ctx, finished2)); err != nil {
		t.Fatal(err)
	}
}

func TestWatchDropsOnlySlowSubscriber(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	hub, id := NewHub(1), uuid.New()
	started, unblocked := make(chan struct{}), make(chan struct{})
	slow := launchWatch(t, ctx, hub, id, func(streamCtx context.Context, _ *tripv1.Position) error {
		close(started)
		<-streamCtx.Done()
		close(unblocked)
		return streamCtx.Err()
	})
	received := make(chan int64)
	fast := launchWatch(t, ctx, hub, id, func(streamCtx context.Context, p *tripv1.Position) error {
		select {
		case received <- p.GetId():
			return nil
		case <-streamCtx.Done():
			return streamCtx.Err()
		}
	})
	for i := int64(1); i <= 3; i++ {
		hub.PublishPosition(domain.Position{ID: i, TripID: id})
		if got := await(t, ctx, received); got != i {
			t.Fatalf("fast subscriber got %d, want %d", got, i)
		}
		if i == 1 {
			await(t, ctx, started)
		}
	}
	if code := status.Code(await(t, ctx, slow)); code != codes.ResourceExhausted {
		t.Fatalf("slow subscriber code = %s", code)
	}
	await(t, ctx, unblocked)
	hub.Close()
	if err := await(t, ctx, fast); err != nil {
		t.Fatal(err)
	}
}

func TestWatchClientCancellation(t *testing.T) {
	ctx, finish := context.WithTimeout(t.Context(), 3*time.Second)
	defer finish()
	clientCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	hub, id := NewHub(1), uuid.New()
	done := launchWatch(t, clientCtx, hub, id, func(context.Context, *tripv1.Position) error {
		return nil
	})
	cancel()
	if err := await(t, ctx, done); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled stream returned %v", err)
	}
	hub.mu.Lock()
	defer hub.mu.Unlock()
	if len(hub.trips) != 0 {
		t.Fatal("cancelled stream remained registered")
	}
}
