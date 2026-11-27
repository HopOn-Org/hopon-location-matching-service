package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"hopon-location-matching-service/internal/adapters/inbound/http/dto"
	"hopon-location-matching-service/internal/application/usecase"
	"hopon-location-matching-service/internal/domain"
)

type NearbySearcher interface {
	Execute(
		ctx context.Context,
		input usecase.FindNearbyDriversInput,
	) (usecase.FindNearbyDriversResult, error)
}

type LocationHandler struct {
	searcher     NearbySearcher
	logger       *slog.Logger
	markerSecret string
	maxRadius    float64
	maxResults   int
}

func NewLocationHandler(
	searcher NearbySearcher,
	logger *slog.Logger,
	markerSecret string,
	maxRadius float64,
	maxResults int,
) *LocationHandler {
	return &LocationHandler{
		searcher:     searcher,
		logger:       logger,
		markerSecret: markerSecret,
		maxRadius:    maxRadius,
		maxResults:   maxResults,
	}
}

func (h *LocationHandler) GetNearbyDrivers(
	w http.ResponseWriter,
	r *http.Request,
) {
	w.Header().Set("Cache-Control", "no-store")

	q := r.URL.Query()

	for key := range q {
		switch key {
		case "lat", "lng", "radius_m", "limit":
		default:
			jsonError(w, http.StatusBadRequest, "invalid query parameter")
			return
		}
	}

	lat, err := queryFloat(q, "lat", true, 0)
	if err != nil {
		jsonError(w, 400, "invalid latitude")
		return
	}

	lng, err := queryFloat(q, "lng", true, 0)
	if err != nil {
		jsonError(w, 400, "invalid longitude")
		return
	}

	radius, err := queryFloat(q, "radius_m", false, 3000)
	if err != nil || radius <= 0 || radius > h.maxRadius {
		jsonError(w, 400, "invalid search radius")
		return
	}

	limit, err := queryInt(q, "limit", 20)
	if err != nil || limit <= 0 || limit > h.maxResults {
		jsonError(w, 400, "invalid result limit")
		return
	}

	point := domain.GeoPoint{
		Latitude:  lat,
		Longitude: lng,
	}

	if err := point.Validate(); err != nil {
		jsonError(w, 400, "invalid GPS coordinates")
		return
	}

	result, err := h.searcher.Execute(
		r.Context(),
		usecase.FindNearbyDriversInput{
			Point:        point,
			RadiusMeters: radius,
			Limit:        limit,
		},
	)

	if err != nil {
		h.logger.Error(
			"Nearby driver search failed",
			"error", err,
		)

		if errors.Is(err, context.DeadlineExceeded) ||
			errors.Is(err, context.Canceled) {
			jsonError(w, http.StatusGatewayTimeout, "search timeout")
			return
		}

		jsonError(
			w,
			http.StatusServiceUnavailable,
			"nearby search temporarily unavailable",
		)
		return
	}

	response := dto.NewNearbyDriversResponse(
		result.Drivers,
		h.markerSecret,
		time.Now().UTC(),
	)

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(response)
}

func queryFloat(
	q url.Values,
	key string,
	required bool,
	fallback float64,
) (float64, error) {
	values, exists := q[key]

	if !exists {
		if required {
			return 0, errors.New("missing query parameter")
		}
		return fallback, nil
	}

	if len(values) != 1 ||
		strings.TrimSpace(values[0]) == "" {
		return 0, errors.New("invalid query parameter")
	}

	value, err := strconv.ParseFloat(values[0], 64)

	if err != nil || math.IsNaN(value) || math.IsInf(value, 0) {
		return 0, errors.New("invalid numeric value")
	}

	return value, nil
}

func queryInt(
	q url.Values,
	key string,
	fallback int,
) (int, error) {
	values, exists := q[key]

	if !exists {
		return fallback, nil
	}

	if len(values) != 1 {
		return 0, errors.New("invalid parameter")
	}

	return strconv.Atoi(values[0])
}

func jsonError(
	w http.ResponseWriter,
	status int,
	message string,
) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)

	_ = json.NewEncoder(w).Encode(
		map[string]string{"error": message},
	)
}
