package ride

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
	"net/url"
	"strings"
	"sync"
	"time"
)

var ErrAssignmentHTTP = errors.New("ride assignment HTTP request failed")

type AssignmentClient struct {
	BaseURL, TokenURL, ClientID, ClientSecret string
	HTTP                                      *http.Client
	mu                                        sync.Mutex
	accessToken                               string
	expiresAt                                 time.Time
}

var _ ports.RideAssignmentClient = (*AssignmentClient)(nil)

func NewAssignmentClient(base, token, id, secret string) *AssignmentClient {
	return &AssignmentClient{BaseURL: strings.TrimRight(base, "/"), TokenURL: token, ClientID: id, ClientSecret: secret, HTTP: &http.Client{Timeout: 5 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
}
func safeServiceURL(raw string) bool {
	u, e := url.Parse(raw)
	if e != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return false
	}
	return u.Scheme == "https" || (u.Scheme == "http" && (u.Hostname() == "127.0.0.1" || u.Hostname() == "localhost"))
}
func decodeBody(body io.Reader, value any, max int64) error {
	b, err := io.ReadAll(io.LimitReader(body, max+1))
	if err != nil || int64(len(b)) > max {
		return ErrAssignmentHTTP
	}
	if json.Unmarshal(b, value) != nil {
		return ErrAssignmentHTTP
	}
	return nil
}
func (c *AssignmentClient) token(ctx context.Context) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if c.accessToken != "" && time.Now().Before(c.expiresAt) {
		return c.accessToken, nil
	}
	values := url.Values{"grant_type": {"client_credentials"}}
	req, err := http.NewRequestWithContext(ctx, "POST", c.TokenURL, strings.NewReader(values.Encode()))
	if err != nil {
		return "", ErrAssignmentHTTP
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.SetBasicAuth(c.ClientID, c.ClientSecret)
	resp, err := c.HTTP.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		return "", ErrAssignmentHTTP
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return "", fmt.Errorf("token endpoint HTTP %d: %w", resp.StatusCode, ErrAssignmentHTTP)
	}
	var data struct {
		AccessToken string `json:"access_token"`
		ExpiresIn   int64  `json:"expires_in"`
		TokenType   string `json:"token_type"`
	}
	if decodeBody(resp.Body, &data, 16384) != nil || data.AccessToken == "" || strings.ContainsAny(data.AccessToken, "\r\n") || data.ExpiresIn < 1 || data.ExpiresIn > 86400 || !strings.EqualFold(data.TokenType, "Bearer") {
		return "", ErrAssignmentHTTP
	}
	life := time.Duration(data.ExpiresIn) * time.Second
	safety := 30 * time.Second
	if life <= safety {
		safety = life / 2
	}
	c.accessToken = data.AccessToken
	c.expiresAt = time.Now().Add(life - safety)
	return c.accessToken, nil
}
func (c *AssignmentClient) AssignDriver(ctx context.Context, ride, driver, vehicle string) error {
	if c == nil || c.HTTP == nil || !safeServiceURL(c.BaseURL) || !safeServiceURL(c.TokenURL) || c.ClientID == "" || c.ClientSecret == "" || !domain.ValidInternalUUID(ride) || !domain.ValidInternalUUID(driver) || !domain.ValidInternalUUID(vehicle) {
		return ErrAssignmentHTTP
	}
	token, err := c.token(ctx)
	if err != nil {
		return err
	}
	body, _ := json.Marshal(map[string]string{"driver_id": driver, "vehicle_id": vehicle})
	req, err := http.NewRequestWithContext(ctx, "POST", c.BaseURL+"/internal/v1/rides/"+url.PathEscape(ride)+"/assign", bytes.NewReader(body))
	if err != nil {
		return ErrAssignmentHTTP
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Idempotency-Key", ride)
	resp, err := c.HTTP.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return ErrAssignmentHTTP
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		if resp.StatusCode == 401 {
			c.mu.Lock()
			if c.accessToken == token {
				c.accessToken = ""
			}
			c.mu.Unlock()
		}
		return fmt.Errorf("assignment endpoint HTTP %d: %w", resp.StatusCode, ErrAssignmentHTTP)
	}
	// Confirm the authoritative response, rather than accepting a cancelled ride
	// or a mismatched assignment hidden behind an HTTP 200.
	var persisted struct {
		ID        string `json:"id"`
		DriverID  string `json:"driver_id"`
		VehicleID string `json:"vehicle_id"`
		Status    string `json:"status"`
	}
	if decodeBody(resp.Body, &persisted, 65536) != nil || persisted.ID != ride || persisted.DriverID != driver || persisted.VehicleID != vehicle {
		return ErrAssignmentHTTP
	}
	switch persisted.Status {
	case "DRIVER_ASSIGNED", "DRIVER_ARRIVED", "IN_PROGRESS", "COMPLETED":
		return nil
	default:
		return ErrAssignmentHTTP
	}
}
