package grpcerror_test

import (
	"errors"
	"fmt"
	"testing"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/Parcifallll/trip-go/internal/domain/trip"
	"github.com/Parcifallll/trip-go/internal/grpc/grpcerror"
)

var errBoom = errors.New("boom")

func TestFrom_MapsDomainErrorsToCodes(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want codes.Code
	}{
		{"validation", &trip.ValidationError{Field: "price", Reason: "must not be negative"}, codes.InvalidArgument},
		{"trip not found", trip.ErrTripNotFound, codes.NotFound},
		{"trip completed", trip.ErrTripCompleted, codes.FailedPrecondition},
		{"driver busy", trip.ErrDriverBusy, codes.AlreadyExists},
		{"unknown", errBoom, codes.Internal},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := status.Code(grpcerror.From(tt.err))
			if got != tt.want {
				t.Errorf("code = %s, want %s", got, tt.want)
			}
		})
	}
}

func TestFrom_WrappedErrors(t *testing.T) {
	wrapped := fmt.Errorf("finish trip: %w", trip.ErrTripCompleted)

	if got := status.Code(grpcerror.From(wrapped)); got != codes.FailedPrecondition {
		t.Errorf("code = %s, want %s", got, codes.FailedPrecondition)
	}
}

func TestFrom_ValidationMessageNamesTheField(t *testing.T) {
	err := grpcerror.From(&trip.ValidationError{Field: "start_point.latitude", Reason: "out of range"})

	if msg := status.Convert(err).Message(); msg != "invalid start_point.latitude: out of range" {
		t.Errorf("message = %q", msg)
	}
}

func TestFrom_InternalDoesNotLeakCauseButKeepsIt(t *testing.T) {
	err := grpcerror.From(errBoom)

	if msg := status.Convert(err).Message(); msg != "internal error" {
		t.Errorf("message = %q, want a generic one", msg)
	}
	if !errors.Is(err, errBoom) {
		t.Error("the original cause must stay reachable for logs and traces")
	}
}

func TestFrom_Nil(t *testing.T) {
	if err := grpcerror.From(nil); err != nil {
		t.Errorf("From(nil) = %v, want nil", err)
	}
}
