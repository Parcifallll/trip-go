package list

import (
	"context"

	"github.com/Parcifallll/trip-go/internal/domain/position"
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

// Handle отдаёт маршрут поездки. Необязательные from, to и limit применяются к уже
// отсортированному списку: сам usecase и HTTP-ручка фильтров не знают.
func (h *Handler) Handle(ctx context.Context, req *tripv1.ListPositionsRequest) (*tripv1.ListPositionsResponse, error) {
	tripID, err := convert.UUID(req.GetTripId(), "trip_id")
	if err != nil {
		return nil, grpcerror.From(err)
	}

	from, err := convert.OptionalTime(req.GetFrom(), "from")
	if err != nil {
		return nil, grpcerror.From(err)
	}

	to, err := convert.OptionalTime(req.GetTo(), "to")
	if err != nil {
		return nil, grpcerror.From(err)
	}

	positions, err := h.uc.Execute(ctx, tripID)
	if err != nil {
		return nil, grpcerror.From(err)
	}

	filtered := make([]position.Position, 0, len(positions))
	for _, p := range positions {
		if from != nil && p.RecordedAt.Before(*from) {
			continue
		}
		if to != nil && p.RecordedAt.After(*to) {
			continue
		}
		if limit := int(req.GetLimit()); limit > 0 && len(filtered) >= limit {
			break
		}

		filtered = append(filtered, p)
	}

	return &tripv1.ListPositionsResponse{Positions: convert.Positions(filtered)}, nil
}
