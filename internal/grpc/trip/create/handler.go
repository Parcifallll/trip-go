package create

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

func (h *Handler) Handle(ctx context.Context, req *tripv1.CreateTripRequest) (*tripv1.Trip, error) {
	in, err := parse(req)
	if err != nil {
		return nil, grpcerror.From(err)
	}

	created, err := h.uc.Execute(ctx, in)
	if err != nil {
		return nil, grpcerror.From(err)
	}

	return convert.Trip(created), nil
}

func parse(req *tripv1.CreateTripRequest) (model.CreateTripInput, error) {
	userID, err := convert.UUID(req.GetUserId(), "user_id")
	if err != nil {
		return model.CreateTripInput{}, err
	}

	driverID, err := convert.UUID(req.GetDriverId(), "driver_id")
	if err != nil {
		return model.CreateTripInput{}, err
	}

	start, err := convert.Coordinates(req.GetStartPoint(), "start_point")
	if err != nil {
		return model.CreateTripInput{}, err
	}

	end, err := convert.Coordinates(req.GetEndPoint(), "end_point")
	if err != nil {
		return model.CreateTripInput{}, err
	}

	return model.CreateTripInput{
		UserID:     userID,
		DriverID:   driverID,
		StartPoint: start,
		EndPoint:   end,
		Price:      req.GetPrice(),
	}, nil
}
