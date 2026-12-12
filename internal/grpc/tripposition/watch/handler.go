package watch

import (
	"errors"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/Parcifallll/trip-go/internal/domain/trip"
	tripv1 "github.com/Parcifallll/trip-go/internal/generated/trip/v1"
	"github.com/Parcifallll/trip-go/internal/grpc/convert"
	"github.com/Parcifallll/trip-go/internal/grpc/grpcerror"
	"github.com/Parcifallll/trip-go/internal/watch"
)

type Handler struct {
	trips tripGetter
	hub   subscriber
}

func New(trips tripGetter, hub subscriber) *Handler {
	return &Handler{trips: trips, hub: hub}
}

// Handle держит поток открытым и отдаёт каждую сохранённую координату поездки. Поток
// закрывается при завершении поездки (чисто, без ошибки), при отвале клиента и при остановке
// сервиса. Если клиент не успевает читать, поток закрывается с RESOURCE_EXHAUSTED.
func (h *Handler) Handle(req *tripv1.WatchTripPositionsRequest, stream grpc.ServerStreamingServer[tripv1.Position]) error {
	ctx := stream.Context()

	tripID, err := convert.UUID(req.GetTripId(), "trip_id")
	if err != nil {
		return grpcerror.From(err)
	}

	// Сначала подписываемся, потом проверяем поездку: так завершение между проверкой
	// и подпиской не пропустится.
	sub, err := h.hub.Subscribe(tripID)
	if err != nil {
		return status.Error(codes.Unavailable, "service is shutting down")
	}
	defer sub.Close()

	t, err := h.trips.Execute(ctx, tripID)
	if err != nil {
		return grpcerror.From(err)
	}

	if t.Status == trip.StatusCompleted {
		return grpcerror.From(trip.ErrTripCompleted)
	}

	for {
		select {
		case p, ok := <-sub.C():
			if !ok {
				return closeReason(sub.Err())
			}

			if err := stream.Send(convert.Position(p)); err != nil {
				if ctx.Err() != nil {
					return status.FromContextError(ctx.Err()).Err()
				}

				return err
			}
		case <-ctx.Done():
			return status.FromContextError(ctx.Err()).Err()
		}
	}
}

func closeReason(err error) error {
	switch {
	case err == nil, errors.Is(err, watch.ErrTripFinished):
		return nil
	case errors.Is(err, watch.ErrSlowConsumer):
		return status.Error(codes.ResourceExhausted, "client is too slow to read positions")
	default:
		return status.Error(codes.Unavailable, "service is shutting down")
	}
}
