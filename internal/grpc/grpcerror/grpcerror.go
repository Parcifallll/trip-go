package grpcerror

import (
	"errors"
	"fmt"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/Parcifallll/trip-go/internal/domain/trip"
)

const internalMessage = "internal error"

// Error несёт gRPC-статус для клиента и исходную причину для логов и трейсов.
type Error struct {
	st    *status.Status
	cause error
}

func (e *Error) Error() string {
	return e.cause.Error()
}

func (e *Error) GRPCStatus() *status.Status {
	return e.st
}

func (e *Error) Unwrap() error {
	return e.cause
}

// From переводит ошибку usecase или домена в gRPC-ошибку. Единственное место маппинга.
func From(err error) error {
	if err == nil {
		return nil
	}

	var validationErr *trip.ValidationError

	var (
		code codes.Code
		msg  string
	)

	switch {
	case errors.As(err, &validationErr):
		code = codes.InvalidArgument
		msg = fmt.Sprintf("invalid %s: %s", validationErr.Field, validationErr.Reason)
	case errors.Is(err, trip.ErrTripNotFound):
		code = codes.NotFound
		msg = "trip not found"
	case errors.Is(err, trip.ErrTripCompleted):
		code = codes.FailedPrecondition
		msg = "operation is not allowed for a completed trip"
	case errors.Is(err, trip.ErrDriverBusy):
		code = codes.AlreadyExists
		msg = "driver already has an active trip"
	default:
		code = codes.Internal
		msg = internalMessage
	}

	return &Error{st: status.New(code, msg), cause: err}
}
