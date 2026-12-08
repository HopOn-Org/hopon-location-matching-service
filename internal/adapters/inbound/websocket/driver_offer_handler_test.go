package websocket

import (
	"context"
	"encoding/json"
	ws "github.com/gorilla/websocket"
	"hopon-location-matching-service/internal/application/usecase"
	"hopon-location-matching-service/internal/domain"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

const wsOfferDriver = "11111111-1111-4111-8111-111111111111"
const wsOfferVehicle = "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa"
const wsOfferRide = "550e8400-e29b-41d4-a716-446655440000"
const wsOfferID = "0123456789abcdef0123456789abcdef"
const wsReservationID = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"

type offerVerifier struct{ denied atomic.Bool }

func (v *offerVerifier) VerifyDriver(_ context.Context, token string) (string, error) {
	if token != "driver-token" || v.denied.Load() {
		return "", ErrUnauthorizedDriver
	}
	return wsOfferDriver, nil
}

type wsOfferStore struct {
	mu             sync.Mutex
	acceptedDriver string
	status         string
}

func (s *wsOfferStore) Create(context.Context, domain.DriverReservation, domain.GeoPoint) (domain.RideOffer, error) {
	return domain.RideOffer{}, nil
}
func (s *wsOfferStore) Current(_ context.Context, id string) (*domain.StoredRideOffer, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.status != "" {
		return nil, nil
	}
	return &domain.StoredRideOffer{Offer: domain.RideOffer{OfferID: wsOfferID, RideID: wsOfferRide, DriverID: id, VehicleID: wsOfferVehicle, Pickup: domain.GeoPoint{Latitude: 6.9, Longitude: 79.9}, ExpiresAt: time.Now().Add(20 * time.Second)}, ReservationID: wsReservationID}, nil
}
func (s *wsOfferStore) assignment() domain.PendingAssignment {
	return domain.PendingAssignment{RideID: wsOfferRide, DriverID: wsOfferDriver, VehicleID: wsOfferVehicle, OfferID: wsOfferID, ReservationID: wsReservationID, Status: s.status}
}
func (s *wsOfferStore) Accept(_ context.Context, id, _, _ string) (domain.PendingAssignment, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.acceptedDriver = id
	s.status = "PENDING"
	return s.assignment(), nil
}
func (s *wsOfferStore) Confirm(context.Context, domain.PendingAssignment) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.status = "CONFIRMED"
	return nil
}
func (s *wsOfferStore) Pending(context.Context, int) ([]domain.PendingAssignment, error) {
	return nil, nil
}
func (s *wsOfferStore) RetryLater(context.Context, string, time.Duration) error { return nil }
func (s *wsOfferStore) AssignmentForDriver(context.Context, string) (*domain.PendingAssignment, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.status == "" {
		return nil, nil
	}
	p := s.assignment()
	return &p, nil
}

type wsOfferLifecycle struct{}

func (wsOfferLifecycle) Release(context.Context, domain.ReleaseReservationRequest) (domain.ReservationReleaseResult, error) {
	return domain.ReservationReleaseResult{Released: true}, nil
}
func (wsOfferLifecycle) RecoverExpired(context.Context, int, int64) (domain.ReservationRecoveryStats, error) {
	return domain.ReservationRecoveryStats{}, nil
}

type wsOfferRideClient struct{}

func (wsOfferRideClient) AssignDriver(context.Context, string, string, string) error { return nil }

type wsOfferEvents struct {
	driver string
	mu     sync.Mutex
}

func (e *wsOfferEvents) Subscribe(_ context.Context, id string) (<-chan string, func(), error) {
	e.mu.Lock()
	e.driver = id
	e.mu.Unlock()
	return make(chan string), func() {}, nil
}
func wsOfferFixture(t *testing.T) (*httptest.Server, *wsOfferStore, *offerVerifier, context.CancelFunc) {
	t.Helper()
	s := &wsOfferStore{}
	v := &offerVerifier{}
	ctx, cancel := context.WithCancel(context.Background())
	h := &DriverOfferHandler{Verifier: v, Offers: usecase.NewDriverOffers(s, wsOfferLifecycle{}, wsOfferRideClient{}, 30*time.Second), Events: &wsOfferEvents{}, AllowedOrigins: map[string]bool{"https://driver.example": true}, Context: ctx}
	server := httptest.NewServer(h)
	t.Cleanup(func() { cancel(); server.Close() })
	return server, s, v, cancel
}
func TestDriverOfferWSAuthentication(t *testing.T) {
	server, _, _, _ := wsOfferFixture(t)
	for _, tc := range []struct {
		token, origin, query string
		want                 int
	}{{"", "", "", 401}, {"passenger-token", "", "", 401}, {"driver-token", "https://evil.example", "", 403}, {"driver-token", "", "?access_token=secret", 400}} {
		h := http.Header{}
		if tc.token != "" {
			h.Set("Authorization", "Bearer "+tc.token)
		}
		if tc.origin != "" {
			h.Set("Origin", tc.origin)
		}
		conn, resp, err := ws.DefaultDialer.Dial("ws"+strings.TrimPrefix(server.URL, "http")+tc.query, h)
		if conn != nil {
			conn.Close()
		}
		if resp != nil {
			resp.Body.Close()
		}
		if err == nil || resp == nil || resp.StatusCode != tc.want {
			t.Fatalf("got %v %+v", err, resp)
		}
	}
}

func TestDriverOfferWSNativeEmptyOriginReceivesOffer(t *testing.T) {
	server, _, _, _ := wsOfferFixture(t)
	headers := http.Header{"Authorization": []string{"Bearer driver-token"}, "Origin": []string{""}}
	conn, response, err := ws.DefaultDialer.Dial("ws"+strings.TrimPrefix(server.URL, "http"), headers)
	if err != nil {
		t.Fatalf("native empty-Origin handshake failed: %v", err)
	}
	defer conn.Close()
	if response.StatusCode != http.StatusSwitchingProtocols {
		t.Fatal("native handshake not upgraded")
	}
	_ = conn.SetReadDeadline(time.Now().Add(3 * time.Second))
	var message struct {
		Type  string           `json:"type"`
		Offer domain.RideOffer `json:"offer"`
	}
	if err := conn.ReadJSON(&message); err != nil || message.Type != "ride.offer" || message.Offer.RideID != wsOfferRide {
		t.Fatal("native connection did not receive offer", err)
	}
}
func TestDriverOfferWSReplayAcceptAndShutdown(t *testing.T) {
	server, store, _, cancel := wsOfferFixture(t)
	h := http.Header{"Authorization": []string{"Bearer driver-token"}}
	c, _, err := ws.DefaultDialer.Dial("ws"+strings.TrimPrefix(server.URL, "http"), h)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	c.SetReadDeadline(time.Now().Add(3 * time.Second))
	_, raw, err := c.ReadMessage()
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), wsReservationID) || strings.Contains(string(raw), wsOfferVehicle) || strings.Contains(string(raw), wsOfferDriver) {
		t.Fatal("private ownership leaked")
	}
	var replay map[string]any
	if json.Unmarshal(raw, &replay) != nil || replay["type"] != "ride.offer" {
		t.Fatal(string(raw))
	}
	if err := c.WriteJSON(map[string]string{"type": "ride.offer.accept", "ride_id": wsOfferRide, "offer_id": wsOfferID, "driver_id": "spoofed-driver"}); err != nil {
		t.Fatal(err)
	}
	var ack map[string]string
	if err := c.ReadJSON(&ack); err != nil || ack["type"] != "ride.offer.accepted" {
		t.Fatalf("%v %v", ack, err)
	}
	store.mu.Lock()
	id := store.acceptedDriver
	store.mu.Unlock()
	if id != wsOfferDriver {
		t.Fatal("client driver identity trusted")
	}
	cancel()
	if _, _, err := c.ReadMessage(); err == nil {
		t.Fatal("shutdown left hijacked connection alive")
	}
}
func TestDriverOfferWSPendingReconnectReplay(t *testing.T) {
	server, store, _, _ := wsOfferFixture(t)
	store.mu.Lock()
	store.status = "PENDING"
	store.mu.Unlock()
	c, _, err := ws.DefaultDialer.Dial("ws"+strings.TrimPrefix(server.URL, "http"), http.Header{"Authorization": []string{"Bearer driver-token"}})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	c.SetReadDeadline(time.Now().Add(3 * time.Second))
	var m map[string]string
	if e := c.ReadJSON(&m); e != nil || m["type"] != "ride.offer.pending" || m["ride_id"] != wsOfferRide {
		t.Fatalf("%v %v", m, e)
	}
}
