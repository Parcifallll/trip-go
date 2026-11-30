package list_test

import (
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"go.uber.org/mock/gomock"

	"github.com/Parcifallll/trip-go/internal/domain/position"
	"github.com/Parcifallll/trip-go/internal/domain/trip"
	api "github.com/Parcifallll/trip-go/internal/generated"
	"github.com/Parcifallll/trip-go/internal/http/position/list"
)

var (
	tripID = uuid.MustParse("11111111-1111-1111-1111-111111111111")
	base   = time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
)

func serve(t *testing.T, uc *MockuseCase) *httptest.ResponseRecorder {
	t.Helper()

	handler := list.New(uc, slog.New(slog.NewTextHandler(io.Discard, nil)))
	req := httptest.NewRequest(http.MethodGet, "/api/v1/trips/"+tripID.String()+"/positions", http.NoBody)
	rec := httptest.NewRecorder()

	handler.Handle(rec, req, tripID)

	return rec
}

func TestHandler_Handle_Success(t *testing.T) {
	ctrl := gomock.NewController(t)
	uc := NewMockuseCase(ctrl)
	uc.EXPECT().Execute(gomock.Any(), tripID).Return([]position.Position{
		{ID: 1, TripID: tripID, Coordinates: trip.Coordinates{Latitude: 59.93, Longitude: 30.33}, RecordedAt: base},
		{ID: 2, TripID: tripID, Coordinates: trip.Coordinates{Latitude: 59.94, Longitude: 30.34}, RecordedAt: base.Add(time.Minute)},
	}, nil)

	rec := serve(t, uc)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
	}

	var got api.TripPositionsResponse
	if err := json.NewDecoder(rec.Body).Decode(&got); err != nil {
		t.Fatalf("decode body: %v", err)
	}
	if len(got.Positions) != 2 {
		t.Fatalf("got %d positions, want 2", len(got.Positions))
	}
	// The handler must keep the order given by the usecase.
	if got.Positions[0].Id != 1 || got.Positions[1].Id != 2 {
		t.Errorf("ids = %d, %d, want 1, 2", got.Positions[0].Id, got.Positions[1].Id)
	}
}

func TestHandler_Handle_EmptyRouteIsEmptyArray(t *testing.T) {
	ctrl := gomock.NewController(t)
	uc := NewMockuseCase(ctrl)
	uc.EXPECT().Execute(gomock.Any(), tripID).Return(nil, nil)

	rec := serve(t, uc)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
	}
	if !strings.Contains(rec.Body.String(), `"positions":[]`) {
		t.Errorf("body = %s, want an empty positions array", rec.Body.String())
	}
}

func TestHandler_Handle_UseCaseErrors(t *testing.T) {
	tests := []struct {
		name       string
		err        error
		wantStatus int
		wantCode   string
	}{
		{
			name:       "trip not found",
			err:        trip.ErrTripNotFound,
			wantStatus: http.StatusNotFound,
			wantCode:   "trip_not_found",
		},
		{
			name:       "internal error",
			err:        errors.New("dial tcp 10.0.0.5:5432: password=secret"),
			wantStatus: http.StatusInternalServerError,
			wantCode:   "internal_error",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			ctrl := gomock.NewController(t)
			uc := NewMockuseCase(ctrl)
			uc.EXPECT().Execute(gomock.Any(), tripID).Return(nil, tc.err)

			rec := serve(t, uc)

			if rec.Code != tc.wantStatus {
				t.Fatalf("status = %d, want %d", rec.Code, tc.wantStatus)
			}
			if strings.Contains(rec.Body.String(), "secret") {
				t.Errorf("response leaks error details: %s", rec.Body.String())
			}

			var p api.Problem
			if err := json.NewDecoder(rec.Body).Decode(&p); err != nil {
				t.Fatalf("decode problem: %v", err)
			}
			if p.Code != tc.wantCode {
				t.Errorf("code = %q, want %q", p.Code, tc.wantCode)
			}
		})
	}
}
