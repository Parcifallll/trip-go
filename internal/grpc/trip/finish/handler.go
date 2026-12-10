package finish

import (
	"context"

	tripv1 "github.com/Parcifallll/trip-go/internal/generated/trip/v1"
	"github.com/Parcifallll/trip-go/internal/grpc/convert"
	"github.com/Parcifallll/trip-go/internal/grpc/grpcerror"
)

type Handler struct {
	uc useCase
}

func New(uc useCase) *Handler {
	return &Handler{uc: uc}
}

func (h *Handler) Handle(ctx context.Context, req *tripv1.FinishTripRequest) (*tripv1.Trip, error) {
	id, err := convert.UUID(req.GetTripId(), "trip_id")
	if err != nil {
		return nil, grpcerror.From(err)
	}

	t, err := h.uc.Execute(ctx, id)
	if err != nil {
		return nil, grpcerror.From(err)
	}

	return convert.Trip(t), nil
}
