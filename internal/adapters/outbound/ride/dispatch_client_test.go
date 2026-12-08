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

func TestDispatchClientAuthenticatedStatusAndNoDriver(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/token" {
			w.Write([]byte(`{"access_token":"service","token_type":"Bearer","expires_in":300}`))
			return
		}
		if r.Header.Get("Authorization") != "Bearer service" {
			t.Error("missing service JWT")
		}
		calls.Add(1)
		if strings.HasSuffix(r.URL.Path, "/dispatch-state") {
			if r.Method != "GET" {
				t.Error("wrong method")
			}
			json.NewEncoder(w).Encode(map[string]string{"status": "SEARCHING", "driver_id": "", "vehicle_id": ""})
			return
		}
		if r.Method != "POST" || !strings.HasSuffix(r.URL.Path, "/no-driver") {
			t.Error("wrong callback")
		}
		json.NewEncoder(w).Encode(map[string]string{"id": testRideID, "status": "NO_DRIVER_FOUND"})
	}))
	defer server.Close()
	c := NewAssignmentClient(server.URL, server.URL+"/token", "matching", "secret")
	if s, e := c.GetRideState(context.Background(), testRideID); e != nil || s.Status != "SEARCHING" {
		t.Fatal(e)
	}
	if e := c.MarkNoDriver(context.Background(), testRideID); e != nil {
		t.Fatal(e)
	}
	if calls.Load() != 2 {
		t.Fatal("missing callbacks")
	}
}
func TestDispatchClientRejectsUnrecognizedStatus(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/token" {
			w.Write([]byte(`{"access_token":"service","token_type":"Bearer","expires_in":300}`))
			return
		}
		w.Write([]byte(`{"status":"UNKNOWN"}`))
	}))
	defer server.Close()
	c := NewAssignmentClient(server.URL, server.URL+"/token", "matching", "secret")
	if _, e := c.GetRideState(context.Background(), testRideID); e == nil {
		t.Fatal("invalid state accepted")
	}
	if e := c.MarkNoDriver(context.Background(), testRideID); e == nil {
		t.Fatal("invalid no-driver response accepted")
	}
}
