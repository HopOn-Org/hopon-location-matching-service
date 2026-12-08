package bootstrap

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/base64"
	"encoding/json"
	"github.com/golang-jwt/jwt/v5"
	"hopon-location-matching-service/internal/platform/config"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestDispatchHTTPServiceAuthentication(t *testing.T) {
	key, e := rsa.GenerateKey(rand.Reader, 2048)
	if e != nil {
		t.Fatal(e)
	}
	jwks := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{"keys": []any{map[string]string{"kty": "RSA", "kid": "dispatch", "use": "sig", "alg": "RS256", "n": base64.RawURLEncoding.EncodeToString(key.N.Bytes()), "e": "AQAB"}}})
	}))
	defer jwks.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	h, e := dispatchHTTP(ctx, nil, config.OfferConfig{Issuer: jwks.URL, JWKSURL: jwks.URL, Audience: "location"}, config.DispatchConfig{RideClientID: "ride-service", SearchWindow: time.Minute})
	if e != nil {
		t.Fatal(e)
	}
	for _, tc := range []struct {
		role, client, audience string
		expiry                 time.Time
		code                   int
	}{{"RIDE_SERVICE", "ride-service", "location", time.Now().Add(time.Minute), 400}, {"PASSENGER", "ride-service", "location", time.Now().Add(time.Minute), 403}, {"RIDE_SERVICE", "passenger", "location", time.Now().Add(time.Minute), 401}, {"RIDE_SERVICE", "ride-service", "ride-api", time.Now().Add(time.Minute), 401}, {"RIDE_SERVICE", "ride-service", "location", time.Now().Add(-time.Minute), 401}} {
		token := jwt.NewWithClaims(jwt.SigningMethodRS256, jwt.MapClaims{"iss": jwks.URL, "sub": "service-account-ride-service", "typ": "Bearer", "azp": tc.client, "aud": tc.audience, "iat": time.Now().Unix(), "exp": tc.expiry.Unix(), "realm_access": map[string]any{"roles": []string{tc.role}}})
		token.Header["kid"] = "dispatch"
		raw, e := token.SignedString(key)
		if e != nil {
			t.Fatal(e)
		}
		for _, path := range []string{"/internal/v1/matches", "/internal/v1/matches/bad-id/cancel"} {
			r := httptest.NewRequest("POST", path, nil)
			r.Header.Set("Authorization", "Bearer "+raw)
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			if w.Code != tc.code {
				t.Fatalf("%s %s: got %d want %d", tc.role, path, w.Code, tc.code)
			}
		}
	}
	r := httptest.NewRequest("POST", "/internal/v1/matches", nil)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != 401 {
		t.Fatal("anonymous internal request accepted")
	}
}
