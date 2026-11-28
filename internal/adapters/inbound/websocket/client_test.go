package websocket

import (
	"context"
	ws "github.com/gorilla/websocket"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestReadSubscriptions(t *testing.T) {
	for _, tc := range []struct {
		name, payload string
		valid         bool
	}{
		{"valid", `{"type":"subscribe","latitude":6.9271,"longitude":79.8612,"radius_meters":3000}`, true},
		{"unknown field", `{"type":"subscribe","access_token":"secret"}`, false},
		{"trailing object", `{"type":"subscribe"}{}`, false},
		{"oversized", strings.Repeat("x", 1025), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			requests := make(chan subscription, 1)
			done := make(chan struct{})
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				conn, err := (&ws.Upgrader{}).Upgrade(w, r, nil)
				if err != nil {
					return
				}
				defer conn.Close()
				defer close(done)
				ctx, cancel := context.WithCancel(r.Context())
				defer cancel()
				readSubscriptions(ctx, cancel, conn, requests)
			}))
			defer server.Close()
			conn, _, err := ws.DefaultDialer.Dial("ws"+strings.TrimPrefix(server.URL, "http"), nil)
			if err != nil {
				t.Fatal(err)
			}
			defer conn.Close()
			if err := conn.WriteMessage(ws.TextMessage, []byte(tc.payload)); err != nil {
				t.Fatal(err)
			}
			if tc.valid {
				select {
				case s := <-requests:
					if s.Radius != 3000 || s.Latitude == nil || *s.Latitude != 6.9271 {
						t.Fatal("incorrect parsed subscription")
					}
				case <-time.After(3 * time.Second):
					t.Fatal("subscription not received")
				}
				conn.Close()
			}
			select {
			case <-done:
			case <-time.After(3 * time.Second):
				t.Fatal("reader did not exit")
			}
			if !tc.valid && len(requests) != 0 {
				t.Fatal("invalid message accepted")
			}
		})
	}
}
