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

type publisherStub struct {
	called int
	args   []any
	err    error
}

func (p *publisherStub) PublishTripCompleted(_ context.Context, tripID, userID, driverID uuid.UUID, price int64, startedAt, finishedAt time.Time) error {
	p.called++
	p.args = []any{tripID, userID, driverID, price, startedAt, finishedAt}
	return p.err
}

type loggerStub struct{ errors int }

func (l *loggerStub) InfoContext(context.Context, string, ...any)  {}
func (l *loggerStub) ErrorContext(context.Context, string, ...any) { l.errors++ }

func TestServiceCreate(t *testing.T) {
	ctrl := gomock.NewController(t)

	repository := NewMockTripRepository(ctrl)
	TxManager := NewMockTxManager(ctrl)

	service := NewService(repository, TxManager, nil)

	input := CreateTripInput{
		UserID:   uuid.MustParse("5cb72c04-7650-45c9-a79b-bcdba0631e0c"),
		DriverID: uuid.MustParse("8860b315-ec86-42eb-a17c-7c163d721ff5"),
		StartPoint: domain.Coordinates{
			Latitude:  59.9398,
			Longitude: 30.3146,
		},
		EndPoint: domain.Coordinates{
			Latitude:  59.9290,
			Longitude: 30.3626,
		},
		Price: 1450,
	}

	repository.EXPECT().
		Create(gomock.Any(), gomock.Any()).
		Return(nil)

	TxManager.EXPECT().
		Do(gomock.Any(), gomock.Any()).
		DoAndReturn(func(
			ctx context.Context,
			fn func(context.Context) error,
		) error {
			return fn(ctx)
		})

	result, err := service.Create(context.Background(), input)
	if err != nil {
		t.Fatalf("ожидалось успешное создание, получена ошибка: %v", err)
	}

	if result.UserID != input.UserID {
		t.Errorf("UserID = %s, want %s", result.UserID, input.UserID)
	}

	if result.DriverID != input.DriverID {
		t.Errorf("DriverID = %s, want %s", result.DriverID, input.DriverID)
	}

	if result.Status != domain.TripStatusActive {
		t.Errorf("Status = %s, want %s", result.Status, domain.TripStatusActive)
	}
}

func TestServiceCreateRepositoryError(t *testing.T) {
	ctrl := gomock.NewController(t)

	repository := NewMockTripRepository(ctrl)
	txManager := NewMockTxManager(ctrl)
	service := NewService(repository, txManager, nil)

	repositoryError := errors.New("ошибка сохранения поездки")

	repository.EXPECT().
		Create(gomock.Any(), gomock.Any()).
		Return(repositoryError)

	txManager.EXPECT().
		Do(gomock.Any(), gomock.Any()).
		DoAndReturn(func(
			ctx context.Context,
			fn func(context.Context) error,
		) error {
			return fn(ctx)
		})

	_, err := service.Create(context.Background(), CreateTripInput{})

	if !errors.Is(err, repositoryError) {
		t.Fatalf("получена ошибка %v, ожидалась %v", err, repositoryError)
	}
}

func TestServiceCreateDriverBusy(t *testing.T) {
	ctrl := gomock.NewController(t)
	repository := NewMockTripRepository(ctrl)
	txManager := NewMockTxManager(ctrl)
	service := NewService(repository, txManager, nil)

	repository.EXPECT().Create(gomock.Any(), gomock.Any()).Return(domain.ErrDriverBusy)
	txManager.EXPECT().Do(gomock.Any(), gomock.Any()).DoAndReturn(func(
		ctx context.Context,
		fn func(context.Context) error,
	) error {
		return fn(ctx)
	})

	_, err := service.Create(context.Background(), CreateTripInput{})
	if !errors.Is(err, domain.ErrDriverBusy) {
		t.Fatalf("получена ошибка %v, ожидалась %v", err, domain.ErrDriverBusy)
	}
}

func TestServiceFinish(t *testing.T) {
	ctrl := gomock.NewController(t)

	repository := NewMockTripRepository(ctrl)
	txManager := NewMockTxManager(ctrl)
	service := NewService(repository, txManager, nil)

	tripID := uuid.MustParse("5fc5e51f-7456-49ed-a73d-daf5912823f3")
	finishedTrip := domain.Trip{
		ID:     tripID,
		Status: domain.TripStatusCompleted,
	}

	repository.EXPECT().
		Finish(gomock.Any(), tripID, gomock.Any()).
		Return(finishedTrip, nil)

	txManager.EXPECT().
		Do(gomock.Any(), gomock.Any()).
		DoAndReturn(func(
			ctx context.Context,
			fn func(context.Context) error,
		) error {
			return fn(ctx)
		})

	result, err := service.Finish(context.Background(), tripID)
	if err != nil {
		t.Fatalf("ожидалось успешное завершение, получена ошибка: %v", err)
	}

	if result.ID != tripID {
		t.Errorf("ID = %s, want %s", result.ID, tripID)
	}

	if result.Status != domain.TripStatusCompleted {
		t.Errorf("Status = %s, want %s", result.Status, domain.TripStatusCompleted)
	}
}

func TestServiceFinishPublishesEvent(t *testing.T) {
	ctrl := gomock.NewController(t)
	repository := NewMockTripRepository(ctrl)
	txManager := NewMockTxManager(ctrl)
	publisher := &publisherStub{}
	service := NewService(repository, txManager, nil, publisher)

	tripID, userID, driverID := uuid.New(), uuid.New(), uuid.New()
	startedAt := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	finishedAt := startedAt.Add(20 * time.Minute)
	finishedTrip := domain.Trip{ID: tripID, UserID: userID, DriverID: driverID, Price: 1450, StartedAt: startedAt, FinishedAt: &finishedAt, Status: domain.TripStatusCompleted}
	repository.EXPECT().Finish(gomock.Any(), tripID, gomock.Any()).Return(finishedTrip, nil)
	txManager.EXPECT().Do(gomock.Any(), gomock.Any()).DoAndReturn(func(ctx context.Context, fn func(context.Context) error) error { return fn(ctx) })

	result, err := service.Finish(context.Background(), tripID)
	if err != nil || result.ID != tripID {
		t.Fatalf("Finish() = %v, %v", result, err)
	}
	if publisher.called != 1 {
		t.Fatalf("PublishTripCompleted called %d times, want 1", publisher.called)
	}
	want := []any{tripID, userID, driverID, int64(1450), startedAt, finishedAt}
	for i := range want {
		if publisher.args[i] != want[i] {
			t.Fatalf("publisher arg %d = %v, want %v", i, publisher.args[i], want[i])
		}
	}
}

func TestServiceFinishPublishErrorDoesNotFailFinish(t *testing.T) {
	ctrl := gomock.NewController(t)
	repository := NewMockTripRepository(ctrl)
	txManager := NewMockTxManager(ctrl)
	logger := &loggerStub{}
	publisher := &publisherStub{err: errors.New("kafka unavailable")}
	service := NewService(repository, txManager, nil, publisher, logger)

	tripID := uuid.New()
	finishedAt := time.Now().UTC()
	finishedTrip := domain.Trip{ID: tripID, Status: domain.TripStatusCompleted, FinishedAt: &finishedAt}
	repository.EXPECT().Finish(gomock.Any(), tripID, gomock.Any()).Return(finishedTrip, nil)
	txManager.EXPECT().Do(gomock.Any(), gomock.Any()).DoAndReturn(func(ctx context.Context, fn func(context.Context) error) error { return fn(ctx) })

	result, err := service.Finish(context.Background(), tripID)
	if err != nil || result.ID != tripID {
		t.Fatalf("Finish() = %v, %v", result, err)
	}
	if logger.errors != 1 {
		t.Fatalf("logger errors = %d, want 1", logger.errors)
	}
}

func TestServiceGetByID(t *testing.T) {
	ctrl := gomock.NewController(t)

	repository := NewMockTripRepository(ctrl)
	txManager := NewMockTxManager(ctrl)
	service := NewService(repository, txManager, nil)

	tripID := uuid.MustParse("5fc5e51f-7456-49ed-a73d-daf5912823f3")
	expectedTrip := domain.Trip{
		ID:     tripID,
		Status: domain.TripStatusActive,
	}

	repository.EXPECT().
		GetByID(gomock.Any(), tripID).
		Return(expectedTrip, nil)

	result, err := service.GetByID(context.Background(), tripID)
	if err != nil {
		t.Fatalf("ожидалось успешное получение, получена ошибка: %v", err)
	}

	if result.ID != expectedTrip.ID {
		t.Errorf("ID = %s, want %s", result.ID, expectedTrip.ID)
	}

	if result.Status != expectedTrip.Status {
		t.Errorf("Status = %s, want %s", result.Status, expectedTrip.Status)
	}
}

func TestServiceGetByIDError(t *testing.T) {
	ctrl := gomock.NewController(t)
	repository := NewMockTripRepository(ctrl)
	service := NewService(repository, NewMockTxManager(ctrl), nil)
	wantErr := errors.New("ошибка чтения поездки")
	tripID := uuid.New()

	repository.EXPECT().GetByID(gomock.Any(), tripID).Return(domain.Trip{}, wantErr)

	_, err := service.GetByID(context.Background(), tripID)
	if !errors.Is(err, wantErr) {
		t.Fatalf("получена ошибка %v, ожидалась %v", err, wantErr)
	}
}

func TestServiceFinishError(t *testing.T) {
	ctrl := gomock.NewController(t)
	repository := NewMockTripRepository(ctrl)
	txManager := NewMockTxManager(ctrl)
	service := NewService(repository, txManager, nil)
	wantErr := errors.New("ошибка завершения поездки")
	tripID := uuid.New()

	repository.EXPECT().Finish(gomock.Any(), tripID, gomock.Any()).Return(domain.Trip{}, wantErr)
	txManager.EXPECT().Do(gomock.Any(), gomock.Any()).DoAndReturn(func(
		ctx context.Context,
		fn func(context.Context) error,
	) error {
		return fn(ctx)
	})

	_, err := service.Finish(context.Background(), tripID)
	if !errors.Is(err, wantErr) {
		t.Fatalf("получена ошибка %v, ожидалась %v", err, wantErr)
	}
}
