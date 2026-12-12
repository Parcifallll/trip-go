package list_test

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
	"github.com/Parcifallll/trip-go/internal/grpc/tripposition/list"
)

var (
	tripID  = uuid.MustParse("11111111-1111-1111-1111-111111111111")
	base    = time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	errBoom = errors.New("boom")
)

func route() []position.Position {
	positions := make([]position.Position, 0, 4)
	for i := range 4 {
		positions = append(positions, position.Position{
			ID:         int64(i + 1),
			TripID:     tripID,
			RecordedAt: base.Add(time.Duration(i) * time.Minute),
		})
	}

	return positions
}

func ids(resp *tripv1.ListPositionsResponse) []int64 {
	out := make([]int64, 0, len(resp.GetPositions()))
	for _, p := range resp.GetPositions() {
		out = append(out, p.GetId())
	}

	return out
}

func TestHandler_ReturnsWholeRouteByDefault(t *testing.T) {
	uc := NewMockuseCase(gomock.NewController(t))
	uc.EXPECT().Execute(gomock.Any(), tripID).Return(route(), nil)

	got, err := list.New(uc).Handle(context.Background(), &tripv1.ListPositionsRequest{TripId: tripID.String()})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if want := []int64{1, 2, 3, 4}; !equal(ids(got), want) {
		t.Errorf("ids = %v, want %v", ids(got), want)
	}
}

func TestHandler_EmptyRouteIsEmptyList(t *testing.T) {
	uc := NewMockuseCase(gomock.NewController(t))
	uc.EXPECT().Execute(gomock.Any(), tripID).Return(nil, nil)

	got, err := list.New(uc).Handle(context.Background(), &tripv1.ListPositionsRequest{TripId: tripID.String()})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got.GetPositions() == nil || len(got.GetPositions()) != 0 {
		t.Errorf("positions = %v, want an empty list", got.GetPositions())
	}
}

func TestHandler_FromToAndLimit(t *testing.T) {
	tests := []struct {
		name string
		req  *tripv1.ListPositionsRequest
		want []int64
	}{
		{"from", &tripv1.ListPositionsRequest{From: timestamppb.New(base.Add(time.Minute))}, []int64{2, 3, 4}},
		{"to", &tripv1.ListPositionsRequest{To: timestamppb.New(base.Add(time.Minute))}, []int64{1, 2}},
		{"range", &tripv1.ListPositionsRequest{
			From: timestamppb.New(base.Add(time.Minute)), To: timestamppb.New(base.Add(2 * time.Minute)),
		}, []int64{2, 3}},
		{"limit", &tripv1.ListPositionsRequest{Limit: 2}, []int64{1, 2}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			uc := NewMockuseCase(gomock.NewController(t))
			uc.EXPECT().Execute(gomock.Any(), tripID).Return(route(), nil)

			tt.req.TripId = tripID.String()

			got, err := list.New(uc).Handle(context.Background(), tt.req)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if !equal(ids(got), tt.want) {
				t.Errorf("ids = %v, want %v", ids(got), tt.want)
			}
		})
	}
}

func TestHandler_UseCaseErrorsAreMappedToCodes(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want codes.Code
	}{
		{"not found", trip.ErrTripNotFound, codes.NotFound},
		{"other", errBoom, codes.Internal},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			uc := NewMockuseCase(gomock.NewController(t))
			uc.EXPECT().Execute(gomock.Any(), tripID).Return(nil, tt.err)

			_, err := list.New(uc).Handle(context.Background(), &tripv1.ListPositionsRequest{TripId: tripID.String()})
			if got := status.Code(err); got != tt.want {
				t.Errorf("code = %s, want %s", got, tt.want)
			}
		})
	}
}

func TestHandler_InvalidRequestNeverReachesUseCase(t *testing.T) {
	tests := map[string]*tripv1.ListPositionsRequest{
		"bad trip id": {TripId: "x"},
		"bad from":    {TripId: tripID.String(), From: &timestamppb.Timestamp{Seconds: 1 << 60}},
		"bad to":      {TripId: tripID.String(), To: &timestamppb.Timestamp{Seconds: 1 << 60}},
	}

	for name, req := range tests {
		t.Run(name, func(t *testing.T) {
			uc := NewMockuseCase(gomock.NewController(t))

			_, err := list.New(uc).Handle(context.Background(), req)
			if got := status.Code(err); got != codes.InvalidArgument {
				t.Errorf("code = %s, want %s", got, codes.InvalidArgument)
			}
		})
	}
}

func equal(a, b []int64) bool {
	if len(a) != len(b) {
		return false
	}

	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}

	return true
}
