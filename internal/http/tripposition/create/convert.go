package create

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"

	"github.com/google/uuid"

	"github.com/Parcifallll/trip-go/internal/domain/trip"
	api "github.com/Parcifallll/trip-go/internal/generated"
	"github.com/Parcifallll/trip-go/internal/model"
)

const maxBodyBytes = 1 << 20

var (
	requiredFields = []string{"coordinates", "recorded_at"}
	coordFields    = []string{"latitude", "longitude"}
)

func parseRequest(w http.ResponseWriter, r *http.Request, tripID uuid.UUID) (model.CreatePositionInput, error) {
	r.Body = http.MaxBytesReader(w, r.Body, maxBodyBytes)

	raw, err := io.ReadAll(r.Body)
	if err != nil {
		return model.CreatePositionInput{}, invalid("body", "cannot be read")
	}

	if err := checkRequired(raw); err != nil {
		return model.CreatePositionInput{}, err
	}

	var body api.CreateTripPositionJSONRequestBody

	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&body); err != nil {
		return model.CreatePositionInput{}, invalid("body", "does not match the schema")
	}

	return model.CreatePositionInput{
		TripID:      tripID,
		Coordinates: trip.Coordinates{Latitude: body.Coordinates.Latitude, Longitude: body.Coordinates.Longitude},
		RecordedAt:  body.RecordedAt,
	}, nil
}

func checkRequired(raw []byte) error {
	var top map[string]json.RawMessage
	if err := json.Unmarshal(raw, &top); err != nil {
		return invalid("body", "must be a valid JSON object")
	}

	for _, field := range requiredFields {
		if !present(top[field]) {
			return invalid(field, "is required")
		}
	}

	var coords map[string]json.RawMessage
	if err := json.Unmarshal(top["coordinates"], &coords); err != nil {
		return invalid("coordinates", "must be an object")
	}
	for _, field := range coordFields {
		if !present(coords[field]) {
			return invalid("coordinates."+field, "is required")
		}
	}

	return nil
}

func present(v json.RawMessage) bool {
	return len(v) > 0 && !bytes.Equal(v, []byte("null"))
}

func invalid(field, reason string) error {
	return &trip.ValidationError{Field: field, Reason: reason}
}
