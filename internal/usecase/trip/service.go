package trip

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"

	domain "github.com/denis-sigma/laboratory-work/internal/domain/trip"
)

type Service struct {
	repository TripRepository
	txManager  TxManager
	metrics    Metrics
	logger     Logger
	publisher  EventPublisher
	positions  PositionEvents
}

// PositionEvents receives notifications after a successful database transaction.
type PositionEvents interface {
	PublishPosition(domain.Position)
	FinishTrip(uuid.UUID)
}

type EventPublisher interface {
	PublishTripCompleted(context.Context, uuid.UUID, uuid.UUID, uuid.UUID, int64, time.Time, time.Time) error
}

func NewService(
	repository TripRepository,
	txManager TxManager,
	metrics Metrics,
	dependencies ...any,
) *Service {
	var logger Logger
	var publisher EventPublisher
	var positions PositionEvents
	for _, dependency := range dependencies {
		switch value := dependency.(type) {
		case Logger:
			logger = value
		case EventPublisher:
			publisher = value
		case PositionEvents:
			positions = value
		}
	}
	return &Service{
		repository: repository,
		txManager:  txManager,
		metrics:    metrics,
		logger:     logger,
		publisher:  publisher,
		positions:  positions,
	}
}

type CreateTripInput struct {
	TripID     uuid.UUID
	UserID     uuid.UUID
	DriverID   uuid.UUID
	StartPoint domain.Coordinates
	EndPoint   domain.Coordinates
	Price      int64
}

type SavePositionInput struct {
	TripID      uuid.UUID
	Coordinates domain.Coordinates
	RecordedAt  time.Time
}

func (input CreateTripInput) Validate() error {
	switch {
	case input.UserID == uuid.Nil:
		return errors.New("user_id обязателен")
	case input.DriverID == uuid.Nil:
		return errors.New("driver_id обязателен")
	case input.Price < 0:
		return errors.New("цена не может быть отрицательной")
	}
	if err := input.StartPoint.Validate(); err != nil {
		return fmt.Errorf("start_point: %w", err)
	}
	if err := input.EndPoint.Validate(); err != nil {
		return fmt.Errorf("end_point: %w", err)
	}
	return nil
}

func (s *Service) Create(
	ctx context.Context,
	input CreateTripInput,
) (domain.Trip, error) {
	now := time.Now().UTC()

	tripID := input.TripID
	if tripID == uuid.Nil {
		tripID = uuid.New()
	}
	result := domain.Trip{
		ID:         tripID,
		UserID:     input.UserID,
		DriverID:   input.DriverID,
		StartPoint: input.StartPoint,
		EndPoint:   input.EndPoint,
		Price:      input.Price,
		Status:     domain.TripStatusActive,
		StartedAt:  now,
	}

	err := s.txManager.Do(ctx, func(txCtx context.Context) error {
		return s.repository.Create(txCtx, result)
	})
	if err != nil {
		return domain.Trip{}, err
	}

	if s.metrics != nil {
		s.metrics.TripsCreated(ctx)
	}
	if s.logger != nil {
		s.logger.InfoContext(ctx, "поездка создана", "trip_id", result.ID.String())
	}

	return result, nil
}

func (s *Service) GetByID(
	ctx context.Context,
	id uuid.UUID,
) (domain.Trip, error) {
	return s.repository.GetByID(ctx, id)
}

func (s *Service) Finish(
	ctx context.Context,
	id uuid.UUID,
) (domain.Trip, error) {
	var result domain.Trip

	err := s.txManager.Do(ctx, func(txCtx context.Context) error {
		var err error

		result, err = s.repository.Finish(
			txCtx,
			id,
			time.Now().UTC(),
		)

		return err
	})
	if err != nil {
		return domain.Trip{}, err
	}

	if s.metrics != nil {
		s.metrics.TripsCompleted(ctx)
	}
	if s.positions != nil {
		s.positions.FinishTrip(id)
	}
	if s.logger != nil {
		s.logger.InfoContext(ctx, "поездка завершена", "trip_id", result.ID.String())
	}
	if s.publisher != nil && result.FinishedAt != nil {
		if err := s.publisher.PublishTripCompleted(ctx, result.ID, result.UserID, result.DriverID, result.Price, result.StartedAt, *result.FinishedAt); err != nil && s.logger != nil {
			s.logger.ErrorContext(ctx, "ошибка публикации события завершения поездки", "trip_id", result.ID.String(), "error", err)
		}
	}

	return result, nil
}

func (s *Service) SavePosition(
	ctx context.Context,
	input SavePositionInput,
) (domain.Position, error) {
	position := domain.Position{
		TripID:      input.TripID,
		Coordinates: input.Coordinates,
		RecordedAt:  input.RecordedAt.UTC(),
	}

	var result domain.Position

	err := s.txManager.Do(ctx, func(txCtx context.Context) error {
		var err error

		result, err = s.repository.SavePosition(txCtx, position)

		return err
	})
	if err != nil {
		return domain.Position{}, err
	}
	if s.metrics != nil {
		s.metrics.PositionsSaved(ctx)
	}
	if s.positions != nil {
		s.positions.PublishPosition(result)
	}

	return result, nil
}

func (s *Service) GetPositions(
	ctx context.Context,
	tripID uuid.UUID,
) ([]domain.Position, error) {
	if _, err := s.repository.GetByID(ctx, tripID); err != nil {
		return nil, err
	}

	return s.repository.GetPositions(ctx, tripID)
}

func (s *Service) FindTripsForPositionRequest(
	ctx context.Context,
	staleAfter time.Duration,
) ([]domain.Trip, error) {
	return s.repository.FindTripsForPositionRequest(ctx, staleAfter)
}
