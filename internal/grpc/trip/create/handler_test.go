package create_test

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
	"github.com/Parcifallll/trip-go/internal/grpc/trip/create"
	"github.com/Parcifallll/trip-go/internal/model"
)

var (
	tripID   = uuid.MustParse("11111111-1111-1111-1111-111111111111")
	userID   = uuid.MustParse("22222222-2222-2222-2222-222222222222")
	driverID = uuid.MustParse("33333333-3333-3333-3333-333333333333")
	errBoom  = errors.New("boom")
)

func validRequest() *tripv1.CreateTripRequest {
	return &tripv1.CreateTripRequest{
		UserId:     userID.String(),
		DriverId:   driverID.String(),
		StartPoint: &tripv1.Coordinates{Latitude: 59.9398, Longitude: 30.3146},
		EndPoint:   &tripv1.Coordinates{Latitude: 59.9290, Longitude: 30.3626},
		Price:      1450,
	}
}

func wantInput() model.CreateTripInput {
	return model.CreateTripInput{
		UserID:     userID,
		DriverID:   driverID,
		StartPoint: trip.Coordinates{Latitude: 59.9398, Longitude: 30.3146},
		EndPoint:   trip.Coordinates{Latitude: 59.9290, Longitude: 30.3626},
		Price:      1450,
	}
}

func TestHandler_Success(t *testing.T) {
	ctrl := gomock.NewController(t)
	uc := NewMockuseCase(ctrl)
	uc.EXPECT().Execute(gomock.Any(), wantInput()).Return(trip.Trip{
		ID: tripID, UserID: userID, DriverID: driverID, Price: 1450, Status: trip.StatusActive,
		StartPoint: wantInput().StartPoint, EndPoint: wantInput().EndPoint,
	}, nil)

	got, err := create.New(uc).Handle(context.Background(), validRequest())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got.GetId() != tripID.String() || got.GetStatus() != tripv1.TripStatus_TRIP_STATUS_ACTIVE {
		t.Errorf("response = %v", got)
	}
}

func TestHandler_UseCaseErrorsAreMappedToCodes(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want codes.Code
	}{
		{"validation", &trip.ValidationError{Field: "price", Reason: "must not be negative"}, codes.InvalidArgument},
		{"not found", trip.ErrTripNotFound, codes.NotFound},
		{"completed", trip.ErrTripCompleted, codes.FailedPrecondition},
		{"driver busy", trip.ErrDriverBusy, codes.AlreadyExists},
		{"other", errBoom, codes.Internal},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctrl := gomock.NewController(t)
			uc := NewMockuseCase(ctrl)
			uc.EXPECT().Execute(gomock.Any(), gomock.Any()).Return(trip.Trip{}, tt.err)

			_, err := create.New(uc).Handle(context.Background(), validRequest())
			if got := status.Code(err); got != tt.want {
				t.Errorf("code = %s, want %s", got, tt.want)
			}
		})
	}
}

func TestHandler_InvalidRequestNeverReachesUseCase(t *testing.T) {
	tests := map[string]func(*tripv1.CreateTripRequest){
		"bad user id":    func(r *tripv1.CreateTripRequest) { r.UserId = "x" },
		"bad driver id":  func(r *tripv1.CreateTripRequest) { r.DriverId = "" },
		"no start point": func(r *tripv1.CreateTripRequest) { r.StartPoint = nil },
		"no end point":   func(r *tripv1.CreateTripRequest) { r.EndPoint = nil },
	}

	for name, mutate := range tests {
		t.Run(name, func(t *testing.T) {
			uc := NewMockuseCase(gomock.NewController(t))
			req := validRequest()
			mutate(req)

			_, err := create.New(uc).Handle(context.Background(), req)
			if got := status.Code(err); got != codes.InvalidArgument {
				t.Errorf("code = %s, want %s", got, codes.InvalidArgument)
			}
		})
	}
}
