package createfromcommand_test

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"
	"go.uber.org/mock/gomock"

	"github.com/Parcifallll/trip-go/internal/domain/trip"
	"github.com/Parcifallll/trip-go/internal/model"
	"github.com/Parcifallll/trip-go/internal/usecase/trip/createfromcommand"
)

var (
	commandID = uuid.MustParse("44444444-4444-4444-4444-444444444444")
	tripID    = uuid.MustParse("11111111-1111-1111-1111-111111111111")
	errBoom   = errors.New("boom")
)

type fixture struct {
	creator  *MocktripCreator
	commands *MockcommandRepository
	tx       *MocktxManager
	uc       *createfromcommand.UseCase
}

func newFixture(t *testing.T) *fixture {
	t.Helper()

	ctrl := gomock.NewController(t)
	f := &fixture{
		creator:  NewMocktripCreator(ctrl),
		commands: NewMockcommandRepository(ctrl),
		tx:       NewMocktxManager(ctrl),
	}

	f.tx.EXPECT().Do(gomock.Any(), gomock.Any()).
		DoAndReturn(func(ctx context.Context, fn func(context.Context) error) error { return fn(ctx) }).
		AnyTimes()

	f.uc = createfromcommand.New(f.creator, f.commands, f.tx)

	return f
}

func input() model.CreateTripCommandInput {
	return model.CreateTripCommandInput{
		CommandID: commandID,
		Trip:      model.CreateTripInput{Price: 1450},
	}
}

func TestUseCase_Execute_CreatesTripAndRemembersCommand(t *testing.T) {
	f := newFixture(t)

	f.commands.EXPECT().Exists(gomock.Any(), commandID).Return(false, nil)
	f.creator.EXPECT().Execute(gomock.Any(), input().Trip).Return(trip.Trip{ID: tripID}, nil)
	f.commands.EXPECT().Save(gomock.Any(), commandID, tripID).Return(nil)

	got, err := f.uc.Execute(context.Background(), input())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got.ID != tripID {
		t.Errorf("trip id = %s, want %s", got.ID, tripID)
	}
}

func TestUseCase_Execute_DuplicateDoesNotCreateSecondTrip(t *testing.T) {
	f := newFixture(t)

	f.commands.EXPECT().Exists(gomock.Any(), commandID).Return(true, nil)

	_, err := f.uc.Execute(context.Background(), input())
	if !errors.Is(err, trip.ErrCommandAlreadyProcessed) {
		t.Fatalf("error = %v, want %v", err, trip.ErrCommandAlreadyProcessed)
	}
}

func TestUseCase_Execute_ConcurrentDuplicateIsStillADuplicate(t *testing.T) {
	f := newFixture(t)

	f.commands.EXPECT().Exists(gomock.Any(), commandID).Return(false, nil)
	f.creator.EXPECT().Execute(gomock.Any(), gomock.Any()).Return(trip.Trip{ID: tripID}, nil)
	f.commands.EXPECT().Save(gomock.Any(), commandID, tripID).Return(trip.ErrCommandAlreadyProcessed)

	_, err := f.uc.Execute(context.Background(), input())
	if !errors.Is(err, trip.ErrCommandAlreadyProcessed) {
		t.Fatalf("error = %v, want %v", err, trip.ErrCommandAlreadyProcessed)
	}
}

func TestUseCase_Execute_DriverBusyIsNotADuplicate(t *testing.T) {
	f := newFixture(t)

	f.commands.EXPECT().Exists(gomock.Any(), commandID).Return(false, nil)
	f.creator.EXPECT().Execute(gomock.Any(), gomock.Any()).Return(trip.Trip{}, trip.ErrDriverBusy)

	_, err := f.uc.Execute(context.Background(), input())
	if !errors.Is(err, trip.ErrDriverBusy) {
		t.Fatalf("error = %v, want %v", err, trip.ErrDriverBusy)
	}
	if errors.Is(err, trip.ErrCommandAlreadyProcessed) {
		t.Error("a busy driver must not be reported as a duplicate")
	}
}

func TestUseCase_Execute_Errors(t *testing.T) {
	t.Run("exists fails", func(t *testing.T) {
		f := newFixture(t)
		f.commands.EXPECT().Exists(gomock.Any(), commandID).Return(false, errBoom)

		if _, err := f.uc.Execute(context.Background(), input()); !errors.Is(err, errBoom) {
			t.Fatalf("error = %v, want %v", err, errBoom)
		}
	})

	t.Run("save fails", func(t *testing.T) {
		f := newFixture(t)
		f.commands.EXPECT().Exists(gomock.Any(), commandID).Return(false, nil)
		f.creator.EXPECT().Execute(gomock.Any(), gomock.Any()).Return(trip.Trip{ID: tripID}, nil)
		f.commands.EXPECT().Save(gomock.Any(), commandID, tripID).Return(errBoom)

		if _, err := f.uc.Execute(context.Background(), input()); !errors.Is(err, errBoom) {
			t.Fatalf("error = %v, want %v", err, errBoom)
		}
	})
}
