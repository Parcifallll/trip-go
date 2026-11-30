package trip_test

import (
	"errors"
	"testing"

	"github.com/Parcifallll/trip-go/internal/domain/trip"
)

func TestTrip_EnsureActive(t *testing.T) {
	t.Run("active trip passes", func(t *testing.T) {
		tr := validTrip()

		if err := tr.EnsureActive(); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
	})

	t.Run("completed trip is rejected", func(t *testing.T) {
		tr := validTrip()
		if err := tr.Finish(finishAt); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}

		err := tr.EnsureActive()

		if !errors.Is(err, trip.ErrTripCompleted) {
			t.Fatalf("error = %v, want %v", err, trip.ErrTripCompleted)
		}
	})
}
