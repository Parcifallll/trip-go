//go:build integration

package trip_test

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"

	domain "github.com/Parcifallll/trip-go/internal/domain/trip"
)

func (e *env) insertTripAt(t *testing.T, startedAgo time.Duration, positionAgo *time.Duration, completed bool) domain.Trip {
	t.Helper()

	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Microsecond)

	tr := newTrip()
	tr.StartedAt = now.Add(-startedAgo)
	e.track(t, tr.ID)

	if err := e.trips.Save(ctx, tr); err != nil {
		t.Fatalf("save trip: %v", err)
	}
	if positionAgo != nil {
		if err := e.trips.UpdateLastPositionAt(ctx, tr.ID, now.Add(-*positionAgo)); err != nil {
			t.Fatalf("update last position: %v", err)
		}
	}
	if completed {
		if err := tr.Finish(now); err != nil {
			t.Fatalf("finish trip: %v", err)
		}
		if err := e.trips.Update(ctx, tr); err != nil {
			t.Fatalf("update trip: %v", err)
		}
	}

	return tr
}

func TestRepository_ListStale(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	staleAfter := time.Minute

	ago := func(d time.Duration) *time.Duration { return &d }

	noPositionOld := e.insertTripAt(t, 5*time.Minute, nil, false)
	noPositionMid := e.insertTripAt(t, 3*time.Minute, nil, false)
	oldPosition := e.insertTripAt(t, 30*time.Minute, ago(2*time.Minute), false)

	noPositionRecent := e.insertTripAt(t, 10*time.Second, nil, false)
	freshPosition := e.insertTripAt(t, 30*time.Minute, ago(10*time.Second), false)
	completedOld := e.insertTripAt(t, 5*time.Minute, nil, true)

	got, err := e.trips.ListStale(ctx, staleAfter)
	if err != nil {
		t.Fatalf("list stale: %v", err)
	}

	ours := map[uuid.UUID]bool{
		noPositionOld.ID: true, noPositionMid.ID: true, oldPosition.ID: true,
		noPositionRecent.ID: true, freshPosition.ID: true, completedOld.ID: true,
	}
	gotIDs := make([]uuid.UUID, 0, len(got))
	for _, s := range got {
		if ours[s.TripID] {
			gotIDs = append(gotIDs, s.TripID)
		}
	}

	want := []uuid.UUID{noPositionOld.ID, noPositionMid.ID, oldPosition.ID}
	if len(gotIDs) != len(want) {
		t.Fatalf("got trips %v, want %v", gotIDs, want)
	}
	for i := range want {
		if gotIDs[i] != want[i] {
			t.Fatalf("got trips %v, want %v", gotIDs, want)
		}
	}

	for _, s := range got {
		if s.TripID != noPositionOld.ID {
			continue
		}
		if s.DriverID != noPositionOld.DriverID {
			t.Errorf("driver_id = %s, want %s", s.DriverID, noPositionOld.DriverID)
		}
		if !s.SilentSince.Equal(noPositionOld.StartedAt) {
			t.Errorf("silent_since = %v, want %v", s.SilentSince, noPositionOld.StartedAt)
		}
	}
}
