package http

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	goredis "github.com/redis/go-redis/v9"
	mqttadapter "hopon-location-matching-service/internal/adapters/inbound/mqtt"
	h3adapter "hopon-location-matching-service/internal/adapters/outbound/h3"
	identityadapter "hopon-location-matching-service/internal/adapters/outbound/identity"
	redisadapter "hopon-location-matching-service/internal/adapters/outbound/redis"
	"hopon-location-matching-service/internal/application/usecase"
	"hopon-location-matching-service/internal/domain"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

type onlineVerifier struct{ id string }

func (v onlineVerifier) VerifyDriver(_ context.Context, token string) (string, error) {
	if token != "driver-jwt" {
		return "", errors.New("unauthorized")
	}
	return v.id, nil
}
func onlineUUID(t *testing.T) string {
	t.Helper()
	var b [16]byte
	if _, e := rand.Read(b[:]); e != nil {
		t.Fatal(e)
	}
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[:4], b[4:6], b[6:8], b[8:10], b[10:])
}
func TestDriverOnlineHTTPRedisMQTTFlow(t *testing.T) {
	if os.Getenv("HOPON_TEST_REDIS_ADDR") == "" {
		t.Skip("requires dedicated Redis on 127.0.0.1:6399")
	}
	if os.Getenv("HOPON_TEST_REDIS_ADDR") != "127.0.0.1:6399" {
		t.Fatal("unsafe Redis address")
	}
	c := goredis.NewClient(&goredis.Options{Addr: "127.0.0.1:6399", DB: 13})
	t.Cleanup(func() { c.Close() })
	ctx := context.Background()
	driver, vehicle := onlineUUID(t), onlineUUID(t)
	eligible := true
	identity := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer driver-jwt" {
			t.Error("identity token missing")
		}
		json.NewEncoder(w).Encode(map[string]any{"driver": map[string]string{"id": driver}, "eligibility": map[string]any{"can_accept_rides": eligible, "eligible_vehicle_ids": []string{vehicle}}, "vehicles": []any{map[string]string{"id": vehicle, "driver_id": driver, "vehicle_type": "MINI"}}})
	}))
	defer identity.Close()
	u := usecase.NewDriverOnline(redisadapter.NewDriverOnlineRepository(c), identityadapter.NewDriverEligibilityClient(identity.URL), strings.Repeat("k", 32), "wss://hopon-mqtt.duckdns.org/mqtt")
	h := &DriverOnlineHandler{Verifier: onlineVerifier{driver}, Online: u, BrokerSecret: strings.Repeat("b", 32)}
	handler := NewRouter(nil, nil, nil, nil, nil, nil, h)
	request := func(method, path, body, token string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		if token != "" {
			r.Header.Set("Authorization", "Bearer "+token)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}
	if w := request("POST", "/api/v1/drivers/me/online", `{"vehicle_id":"`+vehicle+`"}`, ""); w.Code != 401 {
		t.Fatal("anonymous online allowed")
	}
	if w := request("POST", "/api/v1/drivers/me/online", `{"vehicle_id":"`+vehicle+`","driver_id":"spoofed"}`, "driver-jwt"); w.Code != 400 {
		t.Fatal("spoofed body accepted")
	}
	w := request("POST", "/api/v1/drivers/me/online", `{"vehicle_id":"`+vehicle+`"}`, "driver-jwt")
	if w.Code != 200 {
		t.Fatal("online failed", w.Code)
	}
	var s domain.DriverOnlineResponse
	if json.Unmarshal(w.Body.Bytes(), &s) != nil || s.DriverID != driver || s.Status != domain.DriverAvailable || s.MQTT.Password == "" {
		t.Fatal("invalid session response")
	}
	if w.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("credentials can be cached")
	}
	geo, e := h3adapter.NewIndexer(9)
	if e != nil {
		t.Fatal(e)
	}
	point := domain.GeoPoint{Latitude: 6.9271, Longitude: 79.8612}
	cell, e := geo.CellForPoint(point)
	if e != nil {
		t.Fatal(e)
	}
	index := fmt.Sprintf("h3:%d:%s:available", cell.Resolution, cell.ID)
	state := "driver:" + driver + ":state"
	t.Cleanup(func() { c.Del(ctx, state, "driver:"+driver+":online"); c.ZRem(ctx, index, driver) })
	hook := func(path string, body any, secret string) map[string]any {
		raw, _ := json.Marshal(body)
		response := request("POST", path, string(raw), secret)
		var result map[string]any
		json.Unmarshal(response.Body.Bytes(), &result)
		return result
	}
	auth := map[string]any{"username": s.MQTT.Username, "clientid": s.MQTT.ClientID, "password": s.MQTT.Password}
	if r := hook("/internal/v1/mqtt/authenticate", auth, h.BrokerSecret); r["result"] != "allow" || r["is_superuser"] != false {
		t.Fatal("own MQTT credentials rejected")
	}
	if r := hook("/internal/v1/mqtt/authenticate", auth, ""); r["result"] != "deny" {
		t.Fatal("untrusted broker callback accepted")
	}
	topic := "hopon/drivers/" + driver + "/location"
	acl := map[string]any{"username": driver, "clientid": s.MQTT.ClientID, "action": "publish", "topic": topic, "retain": false}
	if r := hook("/internal/v1/mqtt/authorize", acl, h.BrokerSecret); r["result"] != "allow" {
		t.Fatal("own topic denied")
	}
	acl["topic"] = "hopon/drivers/other/location"
	if r := hook("/internal/v1/mqtt/authorize", acl, h.BrokerSecret); r["result"] != "deny" {
		t.Fatal("another driver topic allowed")
	}
	acl["topic"] = topic
	acl["retain"] = true
	if r := hook("/internal/v1/mqtt/authorize", acl, h.BrokerSecret); r["result"] != "deny" {
		t.Fatal("retained location allowed")
	}
	payload, _ := json.Marshal(map[string]any{"driver_id": driver, "vehicle_id": vehicle, "vehicle_type": "MINI", "online_session_id": s.SessionID, "matching_eligible": true, "latitude": point.Latitude, "longitude": point.Longitude, "recorded_at_ms": time.Now().Add(time.Millisecond).UnixMilli()})
	input, e := mqttadapter.ParseLocationMessage(topic, payload)
	if e != nil {
		t.Fatal(e)
	}
	updater := usecase.NewUpdateDriverLocation(geo, redisadapter.NewDriverStateRepository(c, time.Minute, 30*time.Second, true), 30*time.Second, 5*time.Second)
	if _, e = updater.Execute(ctx, input); e != nil {
		t.Fatal(e)
	}
	if _, e = c.ZScore(ctx, index, driver).Result(); e != nil {
		t.Fatal("authorized GPS not searchable", e)
	}
	w = request("GET", "/api/v1/drivers/me/online-session?online_session_id="+s.SessionID, "", "driver-jwt")
	if w.Code != 200 {
		t.Fatal("renew failed", w.Code)
	}
	var renewed domain.DriverOnlineResponse
	json.Unmarshal(w.Body.Bytes(), &renewed)
	if renewed.MQTT.Password != s.MQTT.Password {
		t.Fatal("renewal rotated credentials")
	}
	eligible = false
	w = request("GET", "/api/v1/drivers/me/online-session?online_session_id="+s.SessionID, "", "driver-jwt")
	if w.Code != 403 {
		t.Fatal("revoked eligibility renewed")
	}
	if _, e = c.ZScore(ctx, index, driver).Result(); !errors.Is(e, goredis.Nil) {
		t.Fatal("revoked driver still searchable")
	}
	if r := hook("/internal/v1/mqtt/authenticate", auth, h.BrokerSecret); r["result"] != "deny" {
		t.Fatal("revoked broker credential allowed")
	}
	input.RecordedAt = input.RecordedAt.Add(time.Second)
	if _, e = updater.Execute(ctx, input); !errors.Is(e, domain.ErrOnlineForbidden) {
		t.Fatal("queued GPS revived revoked driver", e)
	}
	w = request("POST", "/api/v1/drivers/me/offline", `{"online_session_id":"`+s.SessionID+`"}`, "driver-jwt")
	if w.Code != 204 {
		t.Fatal("offline retry failed", w.Code)
	}
}
func TestDriverOnlineRejectsMalformedBodyWithoutDependencies(t *testing.T) {
	h := &DriverOnlineHandler{Verifier: onlineVerifier{"11111111-1111-4111-8111-111111111111"}, Online: &usecase.DriverOnline{}}
	for _, raw := range []string{`{"vehicle_id":"x"} {}`, strings.Repeat("x", 17000)} {
		r := httptest.NewRequest("POST", "/api/v1/drivers/me/online", bytes.NewBufferString(raw))
		r.Header.Set("Authorization", "Bearer driver-jwt")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != 400 {
			t.Fatal("bad body accepted", w.Code)
		}
	}
}
