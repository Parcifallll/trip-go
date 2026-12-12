//go:build integration

package position_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Parcifallll/trip-go/internal/config"
	positiondomain "github.com/Parcifallll/trip-go/internal/domain/position"
	domain "github.com/Parcifallll/trip-go/internal/domain/trip"
	"github.com/Parcifallll/trip-go/internal/infra/postgres"
	"github.com/Parcifallll/trip-go/internal/infra/postgres/transaction"
	"github.com/Parcifallll/trip-go/internal/model"
	positionrepo "github.com/Parcifallll/trip-go/internal/repository/position"
	triprepo "github.com/Parcifallll/trip-go/internal/repository/trip"
	positioncreate "github.com/Parcifallll/trip-go/internal/usecase/position/create"
)

var (
	errBoom = errors.New("boom")
	base    = time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
)

type env struct {
	pool      *pgxpool.Pool
	trips     *triprepo.Repository
	positions *positionrepo.Repository
	tx        *transaction.Manager
}

func newEnv(t *testing.T) *env {
	t.Helper()

	t.Chdir("../../..")

	cfg, err := config.Load()
	if err != nil {
		t.Fatalf("load config: %v", err)
	}

	pool, err := postgres.NewPool(context.Background(), postgres.Config{
		URL:             cfg.DatabaseURL,
		MaxConns:        cfg.DatabaseMaxConns,
		MinConns:        cfg.DatabaseMinConns,
		MaxConnLifetime: cfg.DatabaseMaxConnLifetime,
		ConnectTimeout:  cfg.DatabaseConnectTimeout,
	}, nil)
	if err != nil {
		t.Fatalf("connect to database: %v", err)
	}
	t.Cleanup(pool.Close)

	return &env{
		pool:      pool,
		trips:     triprepo.New(pool, cfg.DatabaseQueryTimeout),
		positions: positionrepo.New(pool, cfg.DatabaseQueryTimeout),
		tx:        transaction.NewManager(pool, cfg.DatabaseRollbackTimeout),
	}
}

func (e *env) createTrip(t *testing.T) domain.Trip {
	t.Helper()

	tr := domain.Trip{
		ID:         uuid.New(),
		UserID:     uuid.New(),
		DriverID:   uuid.New(),
		StartPoint: domain.Coordinates{Latitude: 59.93, Longitude: 30.33},
		EndPoint:   domain.Coordinates{Latitude: 59.95, Longitude: 30.35},
		Price:      100,
		Status:     domain.StatusActive,
		StartedAt:  base,
	}
	if err := e.trips.Save(context.Background(), tr); err != nil {
		t.Fatalf("save trip: %v", err)
	}

	t.Cleanup(func() {
		if _, err := e.pool.Exec(context.Background(), "DELETE FROM trips WHERE id = $1", tr.ID); err != nil {
			t.Errorf("cleanup trip %s: %v", tr.ID, err)
		}
	})

	return tr
}

func newPosition(tripID uuid.UUID, recordedAt time.Time) positiondomain.Position {
	return positiondomain.Position{
		TripID:      tripID,
		Coordinates: domain.Coordinates{Latitude: 59.9350, Longitude: 30.3350},
		RecordedAt:  recordedAt,
	}
}

func (e *env) lastPositionAt(t *testing.T, tripID uuid.UUID) *time.Time {
	t.Helper()

	tr, err := e.trips.Get(context.Background(), tripID)
	if err != nil {
		t.Fatalf("get trip: %v", err)
	}

	return tr.LastPositionAt
}

func TestRepository_ListByTrip_OrdersByRecordedAtThenID(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	tr := e.createTrip(t)

	late, err := e.positions.Save(ctx, newPosition(tr.ID, base.Add(2*time.Minute)))
	if err != nil {
		t.Fatalf("save late: %v", err)
	}
	firstTie, err := e.positions.Save(ctx, newPosition(tr.ID, base.Add(time.Minute)))
	if err != nil {
		t.Fatalf("save first tie: %v", err)
	}
	secondTie, err := e.positions.Save(ctx, newPosition(tr.ID, base.Add(time.Minute)))
	if err != nil {
		t.Fatalf("save second tie: %v", err)
	}

	got, err := e.positions.ListByTrip(ctx, tr.ID)
	if err != nil {
		t.Fatalf("list: %v", err)
	}

	want := []int64{firstTie.ID, secondTie.ID, late.ID}
	if len(got) != len(want) {
		t.Fatalf("got %d positions, want %d", len(got), len(want))
	}
	for i, id := range want {
		if got[i].ID != id {
			t.Errorf("position[%d].ID = %d, want %d", i, got[i].ID, id)
		}
	}
}

func TestRepository_ListByTrip_EmptyIsNotNil(t *testing.T) {
	e := newEnv(t)
	tr := e.createTrip(t)

	got, err := e.positions.ListByTrip(context.Background(), tr.ID)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if got == nil || len(got) != 0 {
		t.Fatalf("got %#v, want an empty non-nil slice", got)
	}
}

func TestRepository_UpdateLastPositionAt_NeverMovesBackwards(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	tr := e.createTrip(t)

	if got := e.lastPositionAt(t, tr.ID); got != nil {
		t.Fatalf("initial last_position_at = %v, want nil", got)
	}

	steps := []struct {
		name string
		at   time.Time
		want time.Time
	}{
		{name: "first position sets the value", at: base.Add(10 * time.Minute), want: base.Add(10 * time.Minute)},
		{name: "older position is ignored", at: base.Add(5 * time.Minute), want: base.Add(10 * time.Minute)},
		{name: "newer position moves it forward", at: base.Add(20 * time.Minute), want: base.Add(20 * time.Minute)},
		{name: "equal position changes nothing", at: base.Add(20 * time.Minute), want: base.Add(20 * time.Minute)},
	}

	for _, s := range steps {
		if err := e.trips.UpdateLastPositionAt(ctx, tr.ID, s.at); err != nil {
			t.Fatalf("%s: update: %v", s.name, err)
		}

		got := e.lastPositionAt(t, tr.ID)
		if got == nil || !got.Equal(s.want) {
			t.Errorf("%s: last_position_at = %v, want %v", s.name, got, s.want)
		}
	}
}

type noopCanceller struct{}

func (noopCanceller) Cancel(uuid.UUID) {}

type noopBroadcaster struct{}

func (noopBroadcaster) Publish(positiondomain.Position) {}

type noopMetrics struct{}

func (noopMetrics) PositionSaved(context.Context) {}

type failingUpdateTrips struct {
	*triprepo.Repository

	err error
}

func (f failingUpdateTrips) UpdateLastPositionAt(context.Context, uuid.UUID, time.Time) error {
	return f.err
}

func (e *env) createPosition(tripID uuid.UUID, at time.Time, updateErr error) error {
	now := func() time.Time { return base.Add(time.Hour) }

	var uc *positioncreate.UseCase
	if updateErr != nil {
		uc = positioncreate.New(
			failingUpdateTrips{Repository: e.trips, err: updateErr},
			e.positions, e.tx, noopCanceller{}, noopBroadcaster{}, noopMetrics{}, now,
		)
	} else {
		uc = positioncreate.New(e.trips, e.positions, e.tx, noopCanceller{}, noopBroadcaster{}, noopMetrics{}, now)
	}

	_, err := uc.Execute(context.Background(), model.CreatePositionInput{
		TripID:      tripID,
		Coordinates: newPosition(tripID, at).Coordinates,
		RecordedAt:  at,
	})

	return err
}

func TestCreatePosition_CommitUpdatesBoth(t *testing.T) {
	e := newEnv(t)
	tr := e.createTrip(t)
	at := base.Add(time.Minute)

	if err := e.createPosition(tr.ID, at, nil); err != nil {
		t.Fatalf("create position: %v", err)
	}

	positions, err := e.positions.ListByTrip(context.Background(), tr.ID)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(positions) != 1 {
		t.Fatalf("got %d positions, want 1", len(positions))
	}
	if got := e.lastPositionAt(t, tr.ID); got == nil || !got.Equal(at) {
		t.Errorf("last_position_at = %v, want %v", got, at)
	}
}

func TestCreatePosition_RollbackLeavesNothing(t *testing.T) {
	e := newEnv(t)
	tr := e.createTrip(t)

	err := e.createPosition(tr.ID, base.Add(time.Minute), errBoom)
	if !errors.Is(err, errBoom) {
		t.Fatalf("error = %v, want %v", err, errBoom)
	}

	positions, err := e.positions.ListByTrip(context.Background(), tr.ID)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(positions) != 0 {
		t.Errorf("got %d positions after rollback, want 0", len(positions))
	}
	if got := e.lastPositionAt(t, tr.ID); got != nil {
		t.Errorf("last_position_at = %v after rollback, want nil", got)
	}
}
