package websocket

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/base64"
	"encoding/json"
	"github.com/golang-jwt/jwt/v5"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func TestKeycloakDriverVerifierMapsUserToDriver(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	var identityCalls atomic.Int32
	const user = "22222222-2222-4222-8222-222222222222"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/jwks" {
			json.NewEncoder(w).Encode(map[string]any{"keys": []any{map[string]string{"kty": "RSA", "kid": "test", "use": "sig", "alg": "RS256", "n": base64.RawURLEncoding.EncodeToString(key.PublicKey.N.Bytes()), "e": "AQAB"}}})
			return
		}
		if r.URL.Path != "/api/v1/drivers/me" || r.Header.Get("Authorization") == "" {
			t.Error("wrong identity lookup")
		}
		identityCalls.Add(1)
		json.NewEncoder(w).Encode(map[string]any{"driver": map[string]string{"id": wsOfferDriver, "user_id": user}, "user": map[string]string{"id": user}})
	}))
	defer server.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	v, err := NewKeycloakDriverVerifier(ctx, server.URL+"/jwks", server.URL, "location-api", "driver-app", server.URL)
	if err != nil {
		t.Fatal(err)
	}
	sign := func(role, client, audience string, expiry time.Time) string {
		token := jwt.NewWithClaims(jwt.SigningMethodRS256, jwt.MapClaims{"iss": server.URL, "aud": audience, "azp": client, "sub": "33333333-3333-4333-8333-333333333333", "typ": "Bearer", "iat": time.Now().Unix(), "exp": expiry.Unix(), "realm_access": map[string]any{"roles": []string{role}}})
		token.Header["kid"] = "test"
		raw, e := token.SignedString(key)
		if e != nil {
			t.Fatal(e)
		}
		return raw
	}
	good := sign("DRIVER", "driver-app", "location-api", time.Now().Add(5*time.Minute))
	for i := 0; i < 2; i++ {
		id, e := v.VerifyDriver(ctx, good)
		if e != nil || id != wsOfferDriver {
			t.Fatalf("%s %v", id, e)
		}
	}
	if identityCalls.Load() != 1 {
		t.Fatal("identity mapping not cached")
	}
	for _, raw := range []string{sign("PASSENGER", "driver-app", "location-api", time.Now().Add(time.Minute)), sign("DRIVER", "passenger-app", "location-api", time.Now().Add(time.Minute)), sign("DRIVER", "driver-app", "wrong-api", time.Now().Add(time.Minute)), sign("DRIVER", "driver-app", "location-api", time.Now().Add(-time.Second)), "forged"} {
		if _, e := v.VerifyDriver(ctx, raw); e == nil {
			t.Fatal("invalid token accepted")
		}
	}
	if identityCalls.Load() != 1 {
		t.Fatal("invalid token reached identity service")
	}
}
