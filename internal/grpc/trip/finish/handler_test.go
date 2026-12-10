package finish_test

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"
	"go.uber.org/mock/gomock"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/Parcifallll/trip-go/internal/domain/trip"
	tripv1 "github.com/Parcifallll/trip-go/internal/generated/trip/v1"
	"github.com/Parcifallll/trip-go/internal/grpc/trip/finish"
)

var (
	tripID  = uuid.MustParse("11111111-1111-1111-1111-111111111111")
	errBoom = errors.New("boom")
)

func TestHandler_Success(t *testing.T) {
	uc := NewMockuseCase(gomock.NewController(t))
	uc.EXPECT().Execute(gomock.Any(), tripID).Return(trip.Trip{ID: tripID, Status: trip.StatusCompleted}, nil)

	got, err := finish.New(uc).Handle(context.Background(), &tripv1.FinishTripRequest{TripId: tripID.String()})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got.GetId() != tripID.String() || got.GetStatus() != tripv1.TripStatus_TRIP_STATUS_COMPLETED {
		t.Errorf("response = %v", got)
	}
}

func TestHandler_UseCaseErrorsAreMappedToCodes(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want codes.Code
	}{
		{"not found", trip.ErrTripNotFound, codes.NotFound},
		{"completed", trip.ErrTripCompleted, codes.FailedPrecondition},
		{"driver busy", trip.ErrDriverBusy, codes.AlreadyExists},
		{"validation", &trip.ValidationError{Field: "trip_id", Reason: "bad"}, codes.InvalidArgument},
		{"other", errBoom, codes.Internal},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			uc := NewMockuseCase(gomock.NewController(t))
			uc.EXPECT().Execute(gomock.Any(), tripID).Return(trip.Trip{}, tt.err)

			_, err := finish.New(uc).Handle(context.Background(), &tripv1.FinishTripRequest{TripId: tripID.String()})
			if got := status.Code(err); got != tt.want {
				t.Errorf("code = %s, want %s", got, tt.want)
			}
		})
	}
}

func TestHandler_InvalidTripIDNeverReachesUseCase(t *testing.T) {
	uc := NewMockuseCase(gomock.NewController(t))

	_, err := finish.New(uc).Handle(context.Background(), &tripv1.FinishTripRequest{TripId: "not-a-uuid"})
	if got := status.Code(err); got != codes.InvalidArgument {
		t.Errorf("code = %s, want %s", got, codes.InvalidArgument)
	}
}
