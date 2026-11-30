package list_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"go.uber.org/mock/gomock"

	"github.com/Parcifallll/trip-go/internal/domain/position"
	"github.com/Parcifallll/trip-go/internal/domain/trip"
	"github.com/Parcifallll/trip-go/internal/model"
	"github.com/Parcifallll/trip-go/internal/usecase/position/create"
)

var (
	tripID     = uuid.MustParse("11111111-1111-1111-1111-111111111111")
	now        = time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	recordedAt = now.Add(-time.Minute)
	errBoom    = errors.New("boom")
)

type fixture struct {
	trips     *MocktripRepository
	positions *MockpositionRepository
	tx        *MocktxManager
	canceller *MockstaleCheckCanceller
	metrics   *Mockmetrics
	uc        *create.UseCase
}

func newFixture(t *testing.T) *fixture {
	t.Helper()

	ctrl := gomock.NewController(t)
	f := &fixture{
		trips:     NewMocktripRepository(ctrl),
		positions: NewMockpositionRepository(ctrl),
		tx:        NewMocktxManager(ctrl),
		canceller: NewMockstaleCheckCanceller(ctrl),
		metrics:   NewMockmetrics(ctrl),
	}
	f.uc = create.New(
		f.trips, f.positions, f.tx, f.canceller, f.metrics,
		func() time.Time { return now },
	)

	return f
}

// expectTx makes the mocked transaction manager run the callback inline.
// It is not part of newFixture because validation failures must not open a transaction at all.
func (f *fixture) expectTx() {
	f.tx.EXPECT().Do(gomock.Any(), gomock.Any()).DoAndReturn(
		func(ctx context.Context, fn func(context.Context) error) error {
			return fn(ctx)
		},
	)
}

func validInput() model.CreatePositionInput {
	return model.CreatePositionInput{
		TripID:      tripID,
		Coordinates: trip.Coordinates{Latitude: 59.9350, Longitude: 30.3350},
		RecordedAt:  recordedAt,
	}
}

func activeTrip() trip.Trip {
	return trip.Trip{ID: tripID, Status: trip.StatusActive}
}

func completedTrip() trip.Trip {
	return trip.Trip{ID: tripID, Status: trip.StatusCompleted}
}

func TestUseCase_Execute_Success(t *testing.T) {
	f := newFixture(t)
	f.expectTx()

	in := validInput()
	// The sub-microsecond part must be dropped, because the database cannot store it.
	in.RecordedAt = recordedAt.Add(123 * time.Nanosecond)

	gomock.InOrder(
		f.trips.EXPECT().GetForUpdate(gomock.Any(), tripID).Return(activeTrip(), nil),
		f.positions.EXPECT().Save(gomock.Any(), gomock.Any()).DoAndReturn(
			func(_ context.Context, p position.Position) (position.Position, error) {
				if !p.RecordedAt.Equal(recordedAt) {
					t.Errorf("saved recorded_at = %v, want %v", p.RecordedAt, recordedAt)
				}
				p.ID = 42

				return p, nil
			},
		),
		f.trips.EXPECT().UpdateLastPositionAt(gomock.Any(), tripID, gomock.Any()).DoAndReturn(
			func(_ context.Context, _ uuid.UUID, at time.Time) error {
				if !at.Equal(recordedAt) {
					t.Errorf("last_position_at = %v, want %v", at, recordedAt)
				}

				return nil
			},
		),
		// Cancelling and the metric come strictly after the transaction work.
		f.canceller.EXPECT().Cancel(tripID),
		f.metrics.EXPECT().PositionSaved(gomock.Any()),
	)

	got, err := f.uc.Execute(context.Background(), in)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got.ID != 42 {
		t.Errorf("id = %d, want 42", got.ID)
	}
	if got.TripID != tripID {
		t.Errorf("trip_id = %v, want %v", got.TripID, tripID)
	}
	if !got.RecordedAt.Equal(recordedAt) {
		t.Errorf("recorded_at = %v, want %v", got.RecordedAt, recordedAt)
	}
}

func TestUseCase_Execute_Errors(t *testing.T) {
	invalidCoords := validInput()
	invalidCoords.Coordinates.Latitude = 91

	future := validInput()
	future.RecordedAt = now.Add(position.MaxFutureSkew + time.Second)

	tests := []struct {
		name           string
		in             model.CreatePositionInput
		setup          func(f *fixture)
		wantValidation bool
		wantErr        error
	}{
		{
			name:           "invalid coordinates never reach the database",
			in:             invalidCoords,
			wantValidation: true,
		},
		{
			name:           "recorded_at too far in the future never reaches the database",
			in:             future,
			wantValidation: true,
		},
		{
			name: "trip not found",
			in:   validInput(),
			setup: func(f *fixture) {
				f.expectTx()
				f.trips.EXPECT().GetForUpdate(gomock.Any(), tripID).Return(trip.Trip{}, trip.ErrTripNotFound)
			},
			wantErr: trip.ErrTripNotFound,
		},
		{
			name: "completed trip does not accept positions",
			in:   validInput(),
			setup: func(f *fixture) {
				f.expectTx()
				f.trips.EXPECT().GetForUpdate(gomock.Any(), tripID).Return(completedTrip(), nil)
			},
			wantErr: trip.ErrTripCompleted,
		},
		{
			name: "saving the position fails",
			in:   validInput(),
			setup: func(f *fixture) {
				f.expectTx()
				f.trips.EXPECT().GetForUpdate(gomock.Any(), tripID).Return(activeTrip(), nil)
				f.positions.EXPECT().Save(gomock.Any(), gomock.Any()).Return(position.Position{}, errBoom)
			},
			wantErr: errBoom,
		},
		{
			name: "updating last_position_at fails",
			in:   validInput(),
			setup: func(f *fixture) {
				f.expectTx()
				f.trips.EXPECT().GetForUpdate(gomock.Any(), tripID).Return(activeTrip(), nil)
				f.positions.EXPECT().Save(gomock.Any(), gomock.Any()).Return(position.Position{ID: 1, TripID: tripID, RecordedAt: recordedAt}, nil)
				f.trips.EXPECT().UpdateLastPositionAt(gomock.Any(), tripID, gomock.Any()).Return(errBoom)
			},
			wantErr: errBoom,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// gomock is strict: any call that was not expected here (Cancel, PositionSaved,
			// a repository call after a failure) fails the test, which is what we want.
			f := newFixture(t)
			if tt.setup != nil {
				tt.setup(f)
			}

			_, err := f.uc.Execute(context.Background(), tt.in)

			if tt.wantValidation {
				var verr *trip.ValidationError
				if !errors.As(err, &verr) {
					t.Fatalf("error = %v, want *trip.ValidationError", err)
				}
				return
			}
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("error = %v, want %v", err, tt.wantErr)
			}
		})
	}
}
