package command

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/Masterminds/squirrel"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"

	domain "github.com/Parcifallll/trip-go/internal/domain/trip"
	"github.com/Parcifallll/trip-go/internal/infra/postgres/transaction"
)

const (
	processedCommandsTable = "processed_commands"
	pgUniqueViolation      = "23505"
)

type Repository struct {
	pool    executor
	sb      squirrel.StatementBuilderType
	timeout time.Duration
}

func New(pool executor, queryTimeout time.Duration) *Repository {
	return &Repository{
		pool:    pool,
		sb:      squirrel.StatementBuilder.PlaceholderFormat(squirrel.Dollar),
		timeout: queryTimeout,
	}
}

func (r *Repository) executor(ctx context.Context) executor {
	if tx := transaction.GetTx(ctx); tx != nil {
		return tx
	}

	return r.pool
}

func (r *Repository) Exists(ctx context.Context, commandID uuid.UUID) (bool, error) {
	query, args, err := r.sb.Select("1").
		From(processedCommandsTable).
		Where(squirrel.Eq{"command_id": commandID}).
		Limit(1).
		ToSql()
	if err != nil {
		return false, fmt.Errorf("build select processed command: %w", err)
	}

	ctx, cancel := context.WithTimeout(ctx, r.timeout)
	defer cancel()

	rows, err := r.executor(ctx).Query(ctx, query, args...)
	if err != nil {
		return false, fmt.Errorf("select processed command: %w", err)
	}
	defer rows.Close()

	found := rows.Next()
	if err := rows.Err(); err != nil {
		return false, fmt.Errorf("read processed command: %w", err)
	}

	return found, nil
}

func (r *Repository) Save(ctx context.Context, commandID, tripID uuid.UUID) error {
	query, args, err := r.sb.Insert(processedCommandsTable).
		Columns("command_id", "trip_id").
		Values(commandID, tripID).
		ToSql()
	if err != nil {
		return fmt.Errorf("build insert processed command: %w", err)
	}

	ctx, cancel := context.WithTimeout(ctx, r.timeout)
	defer cancel()

	if _, err := r.executor(ctx).Exec(ctx, query, args...); err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == pgUniqueViolation {
			return domain.ErrCommandAlreadyProcessed
		}

		return fmt.Errorf("insert processed command: %w", err)
	}

	return nil
}
