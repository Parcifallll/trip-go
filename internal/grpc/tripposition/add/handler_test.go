package add_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"go.uber.org/mock/gomock"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/Parcifallll/trip-go/internal/domain/position"
	"github.com/Parcifallll/trip-go/internal/domain/trip"
	tripv1 "github.com/Parcifallll/trip-go/internal/generated/trip/v1"
	"github.com/Parcifallll/trip-go/internal/grpc/tripposition/add"
	"github.com/Parcifallll/trip-go/internal/model"
)

var (
	tripID     = uuid.MustParse("11111111-1111-1111-1111-111111111111")
	recordedAt = time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	errBoom    = errors.New("boom")
)

func validRequest() *tripv1.AddPositionRequest {
	return &tripv1.AddPositionRequest{
		TripId:      tripID.String(),
		Coordinates: &tripv1.Coordinates{Latitude: 59.94, Longitude: 30.31},
		RecordedAt:  timestamppb.New(recordedAt),
	}
}

func TestHandler_Success(t *testing.T) {
	uc := NewMockuseCase(gomock.NewController(t))
	want := model.CreatePositionInput{
		TripID:      tripID,
		Coordinates: trip.Coordinates{Latitude: 59.94, Longitude: 30.31},
		RecordedAt:  recordedAt,
	}
	uc.EXPECT().Execute(gomock.Any(), want).Return(position.Position{
		ID: 5, TripID: tripID, Coordinates: want.Coordinates, RecordedAt: recordedAt,
	}, nil)

	got, err := add.New(uc).Handle(context.Background(), validRequest())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got.GetId() != 5 || got.GetTripId() != tripID.String() || !got.GetRecordedAt().AsTime().Equal(recordedAt) {
		t.Errorf("response = %v", got)
	}
}

func TestHandler_UseCaseErrorsAreMappedToCodes(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want codes.Code
	}{
		{"validation", &trip.ValidationError{Field: "recorded_at", Reason: "is in the future"}, codes.InvalidArgument},
		{"not found", trip.ErrTripNotFound, codes.NotFound},
		{"completed", trip.ErrTripCompleted, codes.FailedPrecondition},
		{"other", errBoom, codes.Internal},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			uc := NewMockuseCase(gomock.NewController(t))
			uc.EXPECT().Execute(gomock.Any(), gomock.Any()).Return(position.Position{}, tt.err)

			_, err := add.New(uc).Handle(context.Background(), validRequest())
			if got := status.Code(err); got != tt.want {
				t.Errorf("code = %s, want %s", got, tt.want)
			}
		})
	}
}

func TestHandler_InvalidRequestNeverReachesUseCase(t *testing.T) {
	tests := map[string]func(*tripv1.AddPositionRequest){
		"bad trip id":    func(r *tripv1.AddPositionRequest) { r.TripId = "x" },
		"no coordinates": func(r *tripv1.AddPositionRequest) { r.Coordinates = nil },
		"no recorded_at": func(r *tripv1.AddPositionRequest) { r.RecordedAt = nil },
	}

	for name, mutate := range tests {
		t.Run(name, func(t *testing.T) {
			uc := NewMockuseCase(gomock.NewController(t))
			req := validRequest()
			mutate(req)

			_, err := add.New(uc).Handle(context.Background(), req)
			if got := status.Code(err); got != codes.InvalidArgument {
				t.Errorf("code = %s, want %s", got, codes.InvalidArgument)
			}
		})
	}
}
