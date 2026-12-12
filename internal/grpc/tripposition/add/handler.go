package add

import (
	"context"

	tripv1 "github.com/Parcifallll/trip-go/internal/generated/trip/v1"
	"github.com/Parcifallll/trip-go/internal/grpc/convert"
	"github.com/Parcifallll/trip-go/internal/grpc/grpcerror"
	"github.com/Parcifallll/trip-go/internal/model"
)

type Handler struct {
	uc useCase
}

func New(uc useCase) *Handler {
	return &Handler{uc: uc}
}

func (h *Handler) Handle(ctx context.Context, req *tripv1.AddPositionRequest) (*tripv1.Position, error) {
	in, err := parse(req)
	if err != nil {
		return nil, grpcerror.From(err)
	}

	p, err := h.uc.Execute(ctx, in)
	if err != nil {
		return nil, grpcerror.From(err)
	}

	return convert.Position(p), nil
}

func parse(req *tripv1.AddPositionRequest) (model.CreatePositionInput, error) {
	tripID, err := convert.UUID(req.GetTripId(), "trip_id")
	if err != nil {
		return model.CreatePositionInput{}, err
	}

	coordinates, err := convert.Coordinates(req.GetCoordinates(), "coordinates")
	if err != nil {
		return model.CreatePositionInput{}, err
	}

	recordedAt, err := convert.RequiredTime(req.GetRecordedAt(), "recorded_at")
	if err != nil {
		return model.CreatePositionInput{}, err
	}

	return model.CreatePositionInput{TripID: tripID, Coordinates: coordinates, RecordedAt: recordedAt}, nil
}
