package handlers

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"hopon-location-matching-service/internal/adapters/inbound/http/dto"
	"hopon-location-matching-service/internal/application/usecase"
	"hopon-location-matching-service/internal/domain"
)

type fakeNearbySearcher struct {
	result usecase.FindNearbyDriversResult
}

func (f *fakeNearbySearcher) Execute(
	ctx context.Context,
	input usecase.FindNearbyDriversInput,
) (usecase.FindNearbyDriversResult, error) {
	return f.result, nil
}

func TestNearbyDriversHandler(t *testing.T) {
	searcher := &fakeNearbySearcher{
		result: usecase.FindNearbyDriversResult{
			Drivers: []domain.NearbyDriver{
				{
					DriverID: "internal-driver-123",
					Point: domain.GeoPoint{
						Latitude:  6.929,
						Longitude: 79.8613,
					},
					DistanceMeters: 212.5,
					LastSeenAt:     time.Now(),
				},
			},
		},
	}

	logger := slog.New(
		slog.NewTextHandler(io.Discard, nil),
	)

	handler := NewLocationHandler(
		searcher,
		logger,
		strings.Repeat("secret", 8),
		5000,
		50,
	)

	request := httptest.NewRequest(
		http.MethodGet,
		"/api/v1/drivers/nearby?lat=6.9271&lng=79.8612&radius_m=3000&limit=20",
		nil,
	)

	recorder := httptest.NewRecorder()
	handler.GetNearbyDrivers(recorder, request)

	if recorder.Code != http.StatusOK {
		t.Fatalf(
			"expected HTTP 200, got %d: %s",
			recorder.Code,
			recorder.Body.String(),
		)
	}

	var response dto.NearbyDriversResponse

	if err := json.Unmarshal(
		recorder.Body.Bytes(),
		&response,
	); err != nil {
		t.Fatal(err)
	}

	if response.Count != 1 || len(response.Drivers) != 1 {
		t.Fatalf("unexpected response: %#v", response)
	}

	if response.Drivers[0].MarkerID == "" {
		t.Fatal("marker ID is missing")
	}

	if strings.Contains(
		recorder.Body.String(),
		"internal-driver-123",
	) {
		t.Fatal("internal driver ID leaked to passenger")
	}
}

func TestNearbyDriversInvalidLatitude(t *testing.T) {
	handler := NewLocationHandler(
		&fakeNearbySearcher{},
		slog.New(slog.NewTextHandler(io.Discard, nil)),
		strings.Repeat("secret", 8),
		5000,
		50,
	)

	request := httptest.NewRequest(
		http.MethodGet,
		"/api/v1/drivers/nearby?lat=100&lng=79.8612",
		nil,
	)

	recorder := httptest.NewRecorder()

	handler.GetNearbyDrivers(recorder, request)

	if recorder.Code != http.StatusBadRequest {
		t.Fatalf(
			"expected HTTP 400, got %d",
			recorder.Code,
		)
	}
}
