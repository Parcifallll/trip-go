package positions

import (
	"sync"
	"sync/atomic"
	"testing"

	"github.com/google/uuid"
)

var testID = uuid.MustParse("11111111-1111-1111-1111-111111111111")

func TestPending_ReserveTwiceIsRejected(t *testing.T) {
	p := newPending()

	if !p.reserve(testID) {
		t.Fatal("first reserve must succeed")
	}
	if p.reserve(testID) {
		t.Fatal("second reserve must be rejected")
	}
}

func TestPending_CancelledTaskIsDiscardedOnClaim(t *testing.T) {
	p := newPending()
	p.reserve(testID)

	p.cancel(testID)

	if p.reserve(testID) {
		t.Fatal("a cancelled task still occupies its queue slot")
	}
	if p.claim(testID) {
		t.Fatal("claim of a cancelled task must fail")
	}
	if p.size() != 0 {
		t.Fatalf("size = %d, want 0 after the cancelled task was dequeued", p.size())
	}
	if !p.reserve(testID) {
		t.Fatal("the trip can be queued again after the cancelled task was dequeued")
	}
}

func TestPending_ProcessingTaskCannotBeCancelledOrDuplicated(t *testing.T) {
	p := newPending()
	p.reserve(testID)

	if !p.claim(testID) {
		t.Fatal("claim of a queued task must succeed")
	}

	p.cancel(testID)
	if p.reserve(testID) {
		t.Fatal("a trip in flight must not be queued again")
	}

	p.done(testID)
	if !p.reserve(testID) {
		t.Fatal("the trip can be queued again after the request is done")
	}
}

func TestPending_ClaimOfUnknownTrip(t *testing.T) {
	p := newPending()

	if p.claim(testID) {
		t.Fatal("claim of an unknown trip must fail")
	}
}

func TestPending_ReleaseForgetsTheTrip(t *testing.T) {
	p := newPending()
	p.reserve(testID)

	p.release(testID)

	if p.size() != 0 {
		t.Fatalf("size = %d, want 0", p.size())
	}
}

func TestPending_ConcurrentReserveHasOneWinner(t *testing.T) {
	const goroutines = 64

	p := newPending()

	var (
		wg      sync.WaitGroup
		winners atomic.Int32
	)
	for range goroutines {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if p.reserve(testID) {
				winners.Add(1)
			}
		}()
	}
	wg.Wait()

	if got := winners.Load(); got != 1 {
		t.Fatalf("winners = %d, want 1", got)
	}
}
