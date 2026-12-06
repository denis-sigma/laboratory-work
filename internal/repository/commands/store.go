package commands

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/denis-sigma/laboratory-work/internal/infra/postgres/transaction"
)

type Store struct {
	pool *pgxpool.Pool
}

var ErrDuplicate = errors.New("command already processed")

func NewStore(pool *pgxpool.Pool) *Store {
	return &Store{pool: pool}
}

// Claim atomically records a command. false means the command was already processed.
func (s *Store) Claim(ctx context.Context, commandID, tripID uuid.UUID) (bool, error) {
	executor := transaction.GetExecutor(ctx, s.pool)
	const query = `
		INSERT INTO processed_commands (command_id, trip_id)
		VALUES ($1, $2)
		ON CONFLICT (command_id) DO NOTHING
		RETURNING command_id`

	var inserted uuid.UUID
	if err := executor.QueryRow(ctx, query, commandID, tripID).Scan(&inserted); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return false, nil
		}
		return false, fmt.Errorf("claim command: %w", err)
	}
	return true, nil
}

func (s *Store) IsProcessed(ctx context.Context, commandID uuid.UUID) (bool, error) {
	executor := transaction.GetExecutor(ctx, s.pool)
	const query = `SELECT EXISTS (SELECT 1 FROM processed_commands WHERE command_id = $1)`
	var exists bool
	if err := executor.QueryRow(ctx, query, commandID).Scan(&exists); err != nil {
		return false, fmt.Errorf("check processed command: %w", err)
	}
	return exists, nil
}

func (s *Store) Lock(ctx context.Context, commandID uuid.UUID) error {
	executor := transaction.GetExecutor(ctx, s.pool)
	if _, err := executor.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1, 0))`, commandID.String()); err != nil {
		return fmt.Errorf("lock command: %w", err)
	}
	return nil
}
