package create_test

import (
	"context"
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
	"github.com/Parcifallll/trip-go/internal/http/position/create"
	"github.com/Parcifallll/trip-go/internal/model"
)

const validBody = `{
	"coordinates": {"latitude": 59.9350, "longitude": 30.3350},
	"recorded_at": "2026-11-30T12:00:05Z"
}`

var (
	tripID     = uuid.MustParse("11111111-1111-1111-1111-111111111111")
	recordedAt = time.Date(2026, 11, 30, 12, 0, 5, 0, time.UTC)
)

func serve(t *testing.T, uc *MockuseCase, body string) *httptest.ResponseRecorder {
	t.Helper()

	handler := create.New(uc, slog.New(slog.NewTextHandler(io.Discard, nil)))
	req := httptest.NewRequest(http.MethodPost, "/api/v1/trips/"+tripID.String()+"/positions", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()

	handler.Handle(rec, req, tripID)

	return rec
}

func decodeProblem(t *testing.T, rec *httptest.ResponseRecorder) api.Problem {
	t.Helper()

	var p api.Problem
	if err := json.NewDecoder(rec.Body).Decode(&p); err != nil {
		t.Fatalf("decode problem: %v", err)
	}

	return p
}

func TestHandler_Handle_Success(t *testing.T) {
	ctrl := gomock.NewController(t)
	uc := NewMockuseCase(ctrl)
	uc.EXPECT().Execute(gomock.Any(), gomock.Any()).DoAndReturn(
		func(_ context.Context, in model.CreatePositionInput) (position.Position, error) {
			if in.TripID != tripID {
				t.Errorf("trip_id = %s, want %s", in.TripID, tripID)
			}
			if in.Coordinates.Latitude != 59.9350 || in.Coordinates.Longitude != 30.3350 {
				t.Errorf("coordinates = %+v", in.Coordinates)
			}
			if !in.RecordedAt.Equal(recordedAt) {
				t.Errorf("recorded_at = %v, want %v", in.RecordedAt, recordedAt)
			}

			return position.Position{ID: 42, TripID: in.TripID, Coordinates: in.Coordinates, RecordedAt: in.RecordedAt}, nil
		},
	)

	rec := serve(t, uc, validBody)

	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusCreated)
	}

	var got api.TripPosition
	if err := json.NewDecoder(rec.Body).Decode(&got); err != nil {
		t.Fatalf("decode body: %v", err)
	}
	if got.Id != 42 {
		t.Errorf("id = %d, want 42", got.Id)
	}
	if got.TripId != tripID {
		t.Errorf("trip_id = %s, want %s", got.TripId, tripID)
	}
	if !got.RecordedAt.Equal(recordedAt) {
		t.Errorf("recorded_at = %v, want %v", got.RecordedAt, recordedAt)
	}
}

func TestHandler_Handle_InvalidBody(t *testing.T) {
	tests := []struct {
		name string
		body string
	}{
		{name: "empty body", body: ""},
		{name: "malformed json", body: "{"},
		{name: "not an object", body: "[]"},
		{name: "null", body: "null"},
		{name: "empty object", body: "{}"},
		{
			name: "unknown field",
			body: `{"coordinates": {"latitude": 59.9, "longitude": 30.3}, "recorded_at": "2026-11-30T12:00:05Z", "extra": 1}`,
		},
		{
			name: "missing coordinates",
			body: `{"recorded_at": "2026-11-30T12:00:05Z"}`,
		},
		{
			name: "missing recorded_at",
			body: `{"coordinates": {"latitude": 59.9, "longitude": 30.3}}`,
		},
		{
			name: "missing latitude",
			body: `{"coordinates": {"longitude": 30.3}, "recorded_at": "2026-11-30T12:00:05Z"}`,
		},
		{
			name: "coordinates is not an object",
			body: `{"coordinates": 5, "recorded_at": "2026-11-30T12:00:05Z"}`,
		},
		{
			name: "recorded_at is not a date",
			body: `{"coordinates": {"latitude": 59.9, "longitude": 30.3}, "recorded_at": "yesterday"}`,
		},
		{
			name: "recorded_at is a number",
			body: `{"coordinates": {"latitude": 59.9, "longitude": 30.3}, "recorded_at": 1764504005}`,
		},
		{
			name: "latitude is a string",
			body: `{"coordinates": {"latitude": "59.9", "longitude": 30.3}, "recorded_at": "2026-11-30T12:00:05Z"}`,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// No EXPECT: the usecase must not be called for a body that fails parsing.
			ctrl := gomock.NewController(t)
			uc := NewMockuseCase(ctrl)

			rec := serve(t, uc, tc.body)

			if rec.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want %d", rec.Code, http.StatusBadRequest)
			}
			if p := decodeProblem(t, rec); p.Code != "invalid_request" {
				t.Errorf("code = %q, want invalid_request", p.Code)
			}
		})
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
			name:       "validation error",
			err:        &trip.ValidationError{Field: "coordinates.latitude", Reason: "must be within [-90, 90]"},
			wantStatus: http.StatusBadRequest,
			wantCode:   "invalid_request",
		},
		{
			name:       "trip not found",
			err:        trip.ErrTripNotFound,
			wantStatus: http.StatusNotFound,
			wantCode:   "trip_not_found",
		},
		{
			name:       "trip completed",
			err:        trip.ErrTripCompleted,
			wantStatus: http.StatusConflict,
			wantCode:   "trip_completed",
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
			uc.EXPECT().Execute(gomock.Any(), gomock.Any()).Return(position.Position{}, tc.err)

			rec := serve(t, uc, validBody)

			if rec.Code != tc.wantStatus {
				t.Fatalf("status = %d, want %d", rec.Code, tc.wantStatus)
			}
			if strings.Contains(rec.Body.String(), "secret") {
				t.Errorf("response leaks error details: %s", rec.Body.String())
			}
			if p := decodeProblem(t, rec); p.Code != tc.wantCode {
				t.Errorf("code = %q, want %q", p.Code, tc.wantCode)
			}
		})
	}
}
