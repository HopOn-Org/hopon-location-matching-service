package maps

import (
	"context"
	"encoding/json"
	"errors"
	"hopon-location-matching-service/internal/domain"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func testPoint() domain.GeoPoint { return domain.GeoPoint{Latitude: 6.9271, Longitude: 79.8612} }

func TestGoogleETAProviderMatrix(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" || r.Header.Get("X-Goog-Api-Key") != "test-key" || r.Header.Get("X-Goog-FieldMask") != routeMatrixFieldMask || r.Header.Get("Content-Type") != "application/json" {
			t.Error("wrong request headers")
		}
		var input struct {
			Origins []struct {
				Waypoint struct {
					Location struct {
						LatLng domainPoint `json:"latLng"`
					} `json:"location"`
				} `json:"waypoint"`
			} `json:"origins"`
			Destinations      []json.RawMessage `json:"destinations"`
			TravelMode        string            `json:"travelMode"`
			RoutingPreference string            `json:"routingPreference"`
		}
		if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
			t.Error(err)
		}
		if len(input.Origins) != 3 || len(input.Destinations) != 1 || input.TravelMode != "DRIVE" || input.RoutingPreference != "TRAFFIC_AWARE" {
			t.Errorf("bad body: %+v", input)
		}
		if len(input.Origins) > 0 && input.Origins[0].Waypoint.Location.LatLng.Latitude != testPoint().Latitude {
			t.Error("wrong coordinates")
		}
		w.Write([]byte(`[{"originIndex":2,"condition":"ROUTE_EXISTS","duration":"60.5s","distanceMeters":550},{"status":{},"condition":"ROUTE_EXISTS","duration":"239s","distanceMeters":2600},{"originIndex":1,"status":{"code":5},"condition":"ROUTE_NOT_FOUND"}]`))
	}))
	defer s.Close()
	p := NewGoogleETAProvider("test-key", time.Second)
	p.Endpoint = s.URL
	got, err := p.ComputePickupETAs(context.Background(), []domain.GeoPoint{testPoint(), testPoint(), testPoint()}, testPoint())
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 || !got[0].Available || got[0].DurationSeconds != 239 || got[0].DistanceMeters != 2600 || got[1].Available || got[2].DurationSeconds != 61 {
		t.Fatalf("wrong mapping: %+v", got)
	}
}

type domainPoint struct {
	Latitude  float64 `json:"latitude"`
	Longitude float64 `json:"longitude"`
}

func TestGoogleETAProviderResponses(t *testing.T) {
	cases := []struct {
		name, body string
		n, status  int
		want       error
	}{
		{"duplicate", `[{"condition":"ROUTE_EXISTS","duration":"1s"},{"condition":"ROUTE_EXISTS","duration":"1s"}]`, 2, 200, ErrGoogleETAMalformed},
		{"missing", `[]`, 1, 200, ErrGoogleETAMalformed},
		{"duration", `[{"condition":"ROUTE_EXISTS","duration":"1m"}]`, 1, 200, ErrGoogleETAMalformed},
		{"negative duration", `[{"condition":"ROUTE_EXISTS","duration":"-1s"}]`, 1, 200, ErrGoogleETAMalformed},
		{"huge duration", `[{"condition":"ROUTE_EXISTS","duration":"86401s"}]`, 1, 200, ErrGoogleETAMalformed},
		{"destination", `[{"destinationIndex":1}]`, 1, 200, ErrGoogleETAMalformed},
		{"origin", `[{"originIndex":1}]`, 1, 200, ErrGoogleETAMalformed},
		{"negative index", `[{"originIndex":-1}]`, 1, 200, ErrGoogleETAMalformed},
		{"condition", `[{"duration":"1s"}]`, 1, 200, ErrGoogleETAMalformed},
		{"negative distance", `[{"condition":"ROUTE_EXISTS","duration":"1s","distanceMeters":-1}]`, 1, 200, ErrGoogleETAMalformed},
		{"trailing", `[{"condition":"ROUTE_EXISTS","duration":"1s"}] {}`, 1, 200, ErrGoogleETAMalformed},
		{"oversized", strings.Repeat(" ", maxMatrixResponseBytes+1), 1, 200, ErrGoogleETAMalformed},
		{"http", `private message`, 1, 429, ErrGoogleETAUnavailable},
		{"unreachable", `[{"condition":"ROUTE_NOT_FOUND"}]`, 1, 200, nil},
		{"element failure", `[{"status":{"code":13}}]`, 1, 200, nil},
		{"zero distance", `[{"condition":"ROUTE_EXISTS","duration":"0s"}]`, 1, 200, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(tc.status); w.Write([]byte(tc.body)) }))
			defer s.Close()
			p := NewGoogleETAProvider("test-key", time.Second)
			p.Endpoint = s.URL
			points := make([]domain.GeoPoint, tc.n)
			_, err := p.ComputePickupETAs(context.Background(), points, testPoint())
			if !errors.Is(err, tc.want) {
				t.Fatalf("got %v, want %v", err, tc.want)
			}
			if err != nil && strings.Contains(err.Error(), "private message") {
				t.Fatal("body leaked")
			}
		})
	}
}

func TestGoogleETAProviderValidationAndTimeout(t *testing.T) {
	calls := 0
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		select {
		case <-r.Context().Done():
		case <-time.After(100 * time.Millisecond):
		}
	}))
	defer s.Close()
	p := NewGoogleETAProvider("test-key", 20*time.Millisecond)
	p.Endpoint = s.URL
	for _, points := range [][]domain.GeoPoint{make([]domain.GeoPoint, 51), {{Latitude: 91}}} {
		if _, err := p.ComputePickupETAs(context.Background(), points, testPoint()); !errors.Is(err, ErrGoogleETAInput) {
			t.Fatal(err)
		}
	}
	if _, err := p.ComputePickupETAs(context.Background(), nil, testPoint()); err != nil || calls != 0 {
		t.Fatal("empty request sent")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := p.ComputePickupETAs(ctx, []domain.GeoPoint{testPoint()}, testPoint()); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if _, err := NewGoogleETAProvider("", 0).ComputePickupETAs(context.Background(), nil, testPoint()); !errors.Is(err, ErrGoogleETAUnconfigured) {
		t.Fatal(err)
	}
	if _, err := p.ComputePickupETAs(context.Background(), []domain.GeoPoint{testPoint()}, testPoint()); !errors.Is(err, ErrGoogleETAUnavailable) {
		t.Fatal(err)
	}
}
