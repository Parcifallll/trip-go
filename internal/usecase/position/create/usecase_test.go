package create_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"go.uber.org/mock/gomock"

	"github.com/Parcifallll/trip-go/internal/domain/position"
	"github.com/Parcifallll/trip-go/internal/domain/trip"
	"github.com/Parcifallll/trip-go/internal/usecase/position/list"
)

var (
	tripID  = uuid.MustParse("11111111-1111-1111-1111-111111111111")
	base    = time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	errBoom = errors.New("boom")
)

type fixture struct {
	trips     *MocktripRepository
	positions *MockpositionRepository
	uc        *list.UseCase
}

func newFixture(t *testing.T) *fixture {
	t.Helper()

	ctrl := gomock.NewController(t)
	f := &fixture{
		trips:     NewMocktripRepository(ctrl),
		positions: NewMockpositionRepository(ctrl),
	}
	f.uc = list.New(f.trips, f.positions)

	return f
}

func TestUseCase_Execute_Success(t *testing.T) {
	f := newFixture(t)

	want := []position.Position{
		{ID: 1, TripID: tripID, RecordedAt: base},
		{ID: 2, TripID: tripID, RecordedAt: base.Add(time.Minute)},
	}
	gomock.InOrder(
		f.trips.EXPECT().Get(gomock.Any(), tripID).Return(trip.Trip{ID: tripID}, nil),
		f.positions.EXPECT().ListByTrip(gomock.Any(), tripID).Return(want, nil),
	)

	got, err := f.uc.Execute(context.Background(), tripID)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(got) != len(want) {
		t.Fatalf("got %d positions, want %d", len(got), len(want))
	}
	for i := range want {
		if got[i].ID != want[i].ID {
			t.Errorf("position[%d].ID = %d, want %d", i, got[i].ID, want[i].ID)
		}
	}
}

func TestUseCase_Execute_TripWithoutPositions(t *testing.T) {
	f := newFixture(t)

	f.trips.EXPECT().Get(gomock.Any(), tripID).Return(trip.Trip{ID: tripID}, nil)
	f.positions.EXPECT().ListByTrip(gomock.Any(), tripID).Return([]position.Position{}, nil)

	got, err := f.uc.Execute(context.Background(), tripID)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(got) != 0 {
		t.Fatalf("got %d positions, want 0", len(got))
	}
}

func TestUseCase_Execute_TripNotFound(t *testing.T) {
	f := newFixture(t)

	// ListByTrip is not expected: gomock fails the test if the usecase calls it.
	f.trips.EXPECT().Get(gomock.Any(), tripID).Return(trip.Trip{}, trip.ErrTripNotFound)

	_, err := f.uc.Execute(context.Background(), tripID)

	if !errors.Is(err, trip.ErrTripNotFound) {
		t.Fatalf("error = %v, want %v", err, trip.ErrTripNotFound)
	}
}

func TestUseCase_Execute_ListFails(t *testing.T) {
	f := newFixture(t)

	f.trips.EXPECT().Get(gomock.Any(), tripID).Return(trip.Trip{ID: tripID}, nil)
	f.positions.EXPECT().ListByTrip(gomock.Any(), tripID).Return(nil, errBoom)

	_, err := f.uc.Execute(context.Background(), tripID)

	if !errors.Is(err, errBoom) {
		t.Fatalf("error = %v, want %v", err, errBoom)
	}
}
