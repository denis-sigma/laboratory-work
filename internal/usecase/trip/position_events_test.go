package trip

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"go.uber.org/mock/gomock"

	domain "github.com/denis-sigma/laboratory-work/internal/domain/trip"
)

type positionEventsStub struct {
	publish func(domain.Position)
	finish  func(uuid.UUID)
}

func (s positionEventsStub) PublishPosition(position domain.Position) { s.publish(position) }
func (s positionEventsStub) FinishTrip(id uuid.UUID)                  { s.finish(id) }

func TestPositionEventsRequireSuccessfulCommit(t *testing.T) {
	rollback := errors.New("commit failed")
	for _, tt := range []struct {
		name string
		err  error
	}{
		{name: "commit"},
		{name: "rollback", err: rollback},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ctrl := gomock.NewController(t)
			repo, tx := NewMockTripRepository(ctrl), NewMockTxManager(ctrl)
			id := uuid.New()
			position := domain.Position{ID: 1, TripID: id, RecordedAt: time.Now().UTC()}
			var published, finished int
			committed := false
			service := NewService(repo, tx, nil, positionEventsStub{
				publish: func(got domain.Position) {
					if !committed || got != position {
						t.Errorf("published position before commit or wrong position: %+v", got)
					}
					published++
				},
				finish: func(got uuid.UUID) {
					if !committed || got != id {
						t.Errorf("finished stream before commit or wrong trip: %s", got)
					}
					finished++
				},
			})
			repo.EXPECT().SavePosition(gomock.Any(), gomock.Any()).Return(position, nil)
			repo.EXPECT().Finish(gomock.Any(), id, gomock.Any()).Return(domain.Trip{ID: id}, nil)
			tx.EXPECT().Do(gomock.Any(), gomock.Any()).Times(2).DoAndReturn(
				func(ctx context.Context, fn func(context.Context) error) error {
					if err := fn(ctx); err != nil {
						return err
					}
					committed = tt.err == nil
					return tt.err
				},
			)
			if _, err := service.SavePosition(t.Context(), SavePositionInput{TripID: id, RecordedAt: position.RecordedAt}); !errors.Is(err, tt.err) {
				t.Fatalf("SavePosition error = %v, want %v", err, tt.err)
			}
			committed = false
			if _, err := service.Finish(t.Context(), id); !errors.Is(err, tt.err) {
				t.Fatalf("Finish error = %v, want %v", err, tt.err)
			}
			want := 0
			if tt.err == nil {
				want = 1
			}
			if published != want || finished != want {
				t.Fatalf("got %d published positions and %d finishes, want %d each", published, finished, want)
			}
		})
	}
}
