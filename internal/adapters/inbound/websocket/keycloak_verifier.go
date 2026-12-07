package websocket

import (
	"context"
	"encoding/json"
	"errors"
	"hopon-location-matching-service/internal/domain"
	"hopon-location-matching-service/internal/platform/auth"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

var ErrUnauthorizedDriver = errors.New("unauthorized driver access token")

type DriverTokenVerifier interface {
	VerifyDriver(context.Context, string) (string, error)
}
type driverMapping struct {
	id    string
	until time.Time
}
type KeycloakDriverVerifier struct {
	Validator   *auth.Validator
	IdentityURL string
	HTTP        *http.Client
	Audience    string
	mu          sync.Mutex
	mappings    map[string]driverMapping
}

func NewKeycloakDriverVerifier(ctx context.Context, jwks, issuer, audience, client, identity string) (*KeycloakDriverVerifier, error) {
	u, err := url.Parse(identity)
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Scheme != "https" && !(u.Scheme == "http" && (u.Hostname() == "127.0.0.1" || u.Hostname() == "localhost"))) {
		return nil, ErrUnauthorizedDriver
	}
	v, err := auth.NewValidator(ctx, issuer, jwks, audience, client)
	if err != nil {
		return nil, err
	}
	return &KeycloakDriverVerifier{Validator: v, IdentityURL: strings.TrimRight(identity, "/"), Audience: audience, HTTP: &http.Client{Timeout: 3 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}, mappings: map[string]driverMapping{}}, nil
}

func (v *KeycloakDriverVerifier) VerifyDriver(ctx context.Context, raw string) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if v == nil || v.Validator == nil || v.HTTP == nil || raw == "" {
		return "", ErrUnauthorizedDriver
	}
	claims, err := v.Validator.Validate(ctx, raw)
	if err != nil {
		return "", ErrUnauthorizedDriver
	}
	if claims.ExpiresAt == nil || !claims.ExpiresAt.Time.After(time.Now()) || !claims.HasRoleForAudience("DRIVER", v.Audience) {
		return "", ErrUnauthorizedDriver
	}
	v.mu.Lock()
	cached, ok := v.mappings[claims.Subject]
	v.mu.Unlock()
	if ok && time.Now().Before(cached.until) {
		return cached.id, nil
	}

	req, err := http.NewRequestWithContext(ctx, "GET", v.IdentityURL+"/api/v1/drivers/me", nil)
	if err != nil {
		return "", ErrUnauthorizedDriver
	}
	req.Header.Set("Authorization", "Bearer "+raw)
	resp, err := v.HTTP.Do(req)
	if err != nil {
		return "", ErrUnauthorizedDriver
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return "", ErrUnauthorizedDriver
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 262145))
	if err != nil || len(body) > 262144 {
		return "", ErrUnauthorizedDriver
	}
	var profile struct {
		Driver struct {
			ID     string `json:"id"`
			UserID string `json:"user_id"`
		} `json:"driver"`
		User struct {
			ID string `json:"id"`
		} `json:"user"`
	}

	if json.Unmarshal(body, &profile) != nil || !domain.ValidInternalUUID(profile.Driver.ID) || !domain.ValidInternalUUID(profile.User.ID) || profile.Driver.UserID != profile.User.ID {
		return "", ErrUnauthorizedDriver
	}
	until := time.Now().Add(time.Minute)
	if claims.ExpiresAt.Time.Before(until) {
		until = claims.ExpiresAt.Time
	}
	v.mu.Lock()
	if len(v.mappings) >= 1000 {
		for subject, m := range v.mappings {
			if time.Now().After(m.until) {
				delete(v.mappings, subject)
			}
		}
	}
	if len(v.mappings) < 1000 {
		v.mappings[claims.Subject] = driverMapping{profile.Driver.ID, until}
	}
	v.mu.Unlock()
	return profile.Driver.ID, nil
}
