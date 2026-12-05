package maps

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"hopon-location-matching-service/internal/application/ports"
	"hopon-location-matching-service/internal/domain"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"
)

const (
	routeMatrixEndpoint    = "https://routes.googleapis.com/distanceMatrix/v2:computeRouteMatrix"
	routeMatrixFieldMask   = "originIndex,destinationIndex,status,condition,distanceMeters,duration"
	maxMatrixOrigins       = 50
	maxMatrixResponseBytes = 1 << 20
)

var (
	ErrGoogleETAUnconfigured = errors.New("Google Routes API key is not configured")
	ErrGoogleETAUnavailable  = errors.New("Google route matrix API unavailable")
	ErrGoogleETAMalformed    = errors.New("invalid Google route matrix response")
	ErrGoogleETAInput        = errors.New("invalid Google route matrix input")
	googleDurationPattern    = regexp.MustCompile(`^[0-9]+(?:\.[0-9]{1,9})?s$`)
)

type GoogleETAProvider struct {
	APIKey   string
	Endpoint string
	Client   *http.Client
}

var _ ports.ETAProvider = (*GoogleETAProvider)(nil)

func NewGoogleETAProvider(apiKey string, timeout time.Duration) *GoogleETAProvider {
	if timeout <= 0 {
		timeout = 4 * time.Second
	}
	return &GoogleETAProvider{APIKey: strings.TrimSpace(apiKey), Endpoint: routeMatrixEndpoint, Client: &http.Client{Timeout: timeout,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
}

func makeMatrixWaypoint(p domain.GeoPoint) map[string]any {
	return map[string]any{"waypoint": map[string]any{"location": map[string]any{"latLng": map[string]float64{"latitude": p.Latitude, "longitude": p.Longitude}}}}
}

type matrixElement struct {
	OriginIndex      int `json:"originIndex"`
	DestinationIndex int `json:"destinationIndex"`
	Status           struct {
		Code int `json:"code"`
	} `json:"status"`
	Condition      string `json:"condition"`
	DistanceMeters int64  `json:"distanceMeters"`
	Duration       string `json:"duration"`
}

func (p *GoogleETAProvider) ComputePickupETAs(ctx context.Context, origins []domain.GeoPoint, pickup domain.GeoPoint) ([]ports.PickupRoute, error) {
	if p == nil || strings.TrimSpace(p.APIKey) == "" || p.Client == nil || p.Endpoint == "" {
		return nil, ErrGoogleETAUnconfigured
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if pickup.Validate() != nil || len(origins) > maxMatrixOrigins {
		return nil, ErrGoogleETAInput
	}

	result := make([]ports.PickupRoute, len(origins))
	waypoints := make([]map[string]any, len(origins))
	for i, origin := range origins {
		if origin.Validate() != nil {
			return nil, ErrGoogleETAInput
		}
		waypoints[i] = makeMatrixWaypoint(origin)
	}
	if len(origins) == 0 {
		return result, nil
	}

	data, err := json.Marshal(map[string]any{"origins": waypoints, "destinations": []map[string]any{makeMatrixWaypoint(pickup)}, "travelMode": "DRIVE", "routingPreference": "TRAFFIC_AWARE", "languageCode": "en", "units": "METRIC"})
	if err != nil {
		return nil, ErrGoogleETAInput
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, p.Endpoint, bytes.NewReader(data))
	if err != nil {
		return nil, ErrGoogleETAUnconfigured
	}

	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Goog-Api-Key", p.APIKey)
	req.Header.Set("X-Goog-FieldMask", routeMatrixFieldMask)
	response, err := p.Client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}

		return nil, ErrGoogleETAUnavailable
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%w: HTTP %d", ErrGoogleETAUnavailable, response.StatusCode)
	}

	body, err := io.ReadAll(io.LimitReader(response.Body, maxMatrixResponseBytes+1))
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, ErrGoogleETAUnavailable
	}
	if len(body) > maxMatrixResponseBytes {
		return nil, ErrGoogleETAMalformed
	}

	var elements []matrixElement
	if json.Unmarshal(body, &elements) != nil || len(elements) != len(origins) {
		return nil, ErrGoogleETAMalformed
	}

	visited := make([]bool, len(origins))
	for _, element := range elements {
		idx := element.OriginIndex
		if idx < 0 || idx >= len(origins) || element.DestinationIndex != 0 || visited[idx] {
			return nil, ErrGoogleETAMalformed
		}

		visited[idx] = true
		if element.Status.Code != 0 || element.Condition == "ROUTE_NOT_FOUND" {
			continue
		}

		if element.Condition != "ROUTE_EXISTS" || element.DistanceMeters < 0 || !googleDurationPattern.MatchString(element.Duration) {
			return nil, ErrGoogleETAMalformed
		}

		duration, err := time.ParseDuration(element.Duration)
		if err != nil || duration < 0 || duration > 24*time.Hour {
			return nil, ErrGoogleETAMalformed
		}

		seconds := int64(duration / time.Second)
		if duration%time.Second != 0 {
			seconds++
		}

		result[idx] = ports.PickupRoute{Available: true, DurationSeconds: seconds, DistanceMeters: element.DistanceMeters}
	}
	return result, nil
}
