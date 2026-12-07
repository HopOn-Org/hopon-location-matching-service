package ride

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

const testRideID = "550e8400-e29b-41d4-a716-446655440000"
const testDriverID = "11111111-1111-4111-8111-111111111111"
const testVehicleID = "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa"

func TestAssignmentClient(t *testing.T) {
	var tokenCalls, calls atomic.Int32
	status := atomic.Int32{}
	status.Store(200)
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/token" {
			tokenCalls.Add(1)
			id, secret, ok := r.BasicAuth()
			if !ok || id != "client" || secret != "secret" || r.FormValue("grant_type") != "client_credentials" {
				t.Error("wrong credentials")
			}
			w.Write([]byte(`{"access_token":"service-token","token_type":"Bearer","expires_in":300}`))
			return
		}
		calls.Add(1)
		if r.Method != "POST" || r.URL.Path != "/internal/v1/rides/"+testRideID+"/assign" || r.Header.Get("Authorization") != "Bearer service-token" || r.Header.Get("Idempotency-Key") != testRideID {
			t.Error("wrong callback")
		}
		var body map[string]string
		if json.NewDecoder(r.Body).Decode(&body) != nil || body["driver_id"] != testDriverID || body["vehicle_id"] != testVehicleID {
			t.Error("wrong callback payload")
		}
		w.WriteHeader(int(status.Load()))
		json.NewEncoder(w).Encode(map[string]string{"id": testRideID, "driver_id": testDriverID, "vehicle_id": testVehicleID, "status": "DRIVER_ASSIGNED"})
	}))
	defer s.Close()
	c := NewAssignmentClient(s.URL, s.URL+"/token", "client", "secret")
	for i := 0; i < 2; i++ {
		if err := c.AssignDriver(context.Background(), testRideID, testDriverID, testVehicleID); err != nil {
			t.Fatal(err)
		}
	}
	if tokenCalls.Load() != 1 || calls.Load() != 2 {
		t.Fatal("token not cached")
	}
	status.Store(409)
	if err := c.AssignDriver(context.Background(), testRideID, testDriverID, testVehicleID); err == nil {
		t.Fatal("conflict confirmed")
	}
	status.Store(401)
	_ = c.AssignDriver(context.Background(), testRideID, testDriverID, testVehicleID)
	status.Store(200)
	if err := c.AssignDriver(context.Background(), testRideID, testDriverID, testVehicleID); err != nil || tokenCalls.Load() != 2 {
		t.Fatal("401 did not refresh credentials on retry")
	}
}
func TestAssignmentClientFailsClosed(t *testing.T) {
	for _, body := range []string{`{}`, `{"status":"CANCELLED"}`, strings.Repeat(" ", 70000)} {
		t.Run("invalid response", func(t *testing.T) {
			s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/token" {
					w.Write([]byte(`{"access_token":"token","token_type":"Bearer","expires_in":300}`))
				} else {
					w.Write([]byte(body))
				}
			}))
			defer s.Close()
			if err := NewAssignmentClient(s.URL, s.URL+"/token", "client", "secret").AssignDriver(context.Background(), testRideID, testDriverID, testVehicleID); err == nil {
				t.Fatal("invalid 200 confirmed")
			}
		})
	}
	if err := NewAssignmentClient("http://untrusted.example", "http://untrusted.example/token", "client", "secret").AssignDriver(context.Background(), testRideID, testDriverID, testVehicleID); err == nil {
		t.Fatal("cleartext remote endpoint accepted")
	}
}
