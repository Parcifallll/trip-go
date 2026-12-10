package server

import (
	"context"

	"google.golang.org/grpc"

	tripv1 "github.com/Parcifallll/trip-go/internal/generated/trip/v1"
)

type (
	createHandler interface {
		Handle(ctx context.Context, req *tripv1.CreateTripRequest) (*tripv1.Trip, error)
	}

	getHandler interface {
		Handle(ctx context.Context, req *tripv1.GetTripRequest) (*tripv1.Trip, error)
	}

	finishHandler interface {
		Handle(ctx context.Context, req *tripv1.FinishTripRequest) (*tripv1.Trip, error)
	}

	addPositionHandler interface {
		Handle(ctx context.Context, req *tripv1.AddPositionRequest) (*tripv1.Position, error)
	}

	listPositionsHandler interface {
		Handle(ctx context.Context, req *tripv1.ListPositionsRequest) (*tripv1.ListPositionsResponse, error)
	}

	watchHandler interface {
		Handle(req *tripv1.WatchTripPositionsRequest, stream grpc.ServerStreamingServer[tripv1.Position]) error
	}
)

// TripService связывает методы сгенерированного интерфейса с обработчиками из пакетов
// по одному на метод.
type TripService struct {
	tripv1.UnimplementedTripServiceServer

	create    createHandler
	get       getHandler
	finish    finishHandler
	add       addPositionHandler
	positions listPositionsHandler
	watch     watchHandler
}

func NewTripService(
	create createHandler,
	get getHandler,
	finish finishHandler,
	add addPositionHandler,
	positions listPositionsHandler,
	watch watchHandler,
) *TripService {
	return &TripService{create: create, get: get, finish: finish, add: add, positions: positions, watch: watch}
}

func (s *TripService) CreateTrip(ctx context.Context, req *tripv1.CreateTripRequest) (*tripv1.Trip, error) {
	return s.create.Handle(ctx, req)
}

func (s *TripService) GetTrip(ctx context.Context, req *tripv1.GetTripRequest) (*tripv1.Trip, error) {
	return s.get.Handle(ctx, req)
}

func (s *TripService) FinishTrip(ctx context.Context, req *tripv1.FinishTripRequest) (*tripv1.Trip, error) {
	return s.finish.Handle(ctx, req)
}

func (s *TripService) AddPosition(ctx context.Context, req *tripv1.AddPositionRequest) (*tripv1.Position, error) {
	return s.add.Handle(ctx, req)
}

func (s *TripService) ListPositions(ctx context.Context, req *tripv1.ListPositionsRequest) (*tripv1.ListPositionsResponse, error) {
	return s.positions.Handle(ctx, req)
}

func (s *TripService) WatchTripPositions(req *tripv1.WatchTripPositionsRequest, stream grpc.ServerStreamingServer[tripv1.Position]) error {
	return s.watch.Handle(req, stream)
}
