package http

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"hopon-location-matching-service/internal/application/usecase"
	"hopon-location-matching-service/internal/domain"
	"io"
	"net/http"
	"strings"
)

type OnlineDriverVerifier interface {
	VerifyDriver(context.Context, string) (string, error)
}
type DriverOnlineHandler struct {
	Verifier     OnlineDriverVerifier
	Online       *usecase.DriverOnline
	BrokerSecret string
}

func onlineJSON(w http.ResponseWriter, code int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	if value != nil {
		_ = json.NewEncoder(w).Encode(value)
	}
}
func onlineBody(w http.ResponseWriter, r *http.Request, v any) bool {
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16384))
	d.DisallowUnknownFields()
	if d.Decode(v) != nil {
		return false
	}
	var extra any
	return errors.Is(d.Decode(&extra), io.EOF)
}
func onlineError(w http.ResponseWriter, err error) {
	code := 503
	switch {
	case errors.Is(err, domain.ErrOnlineInvalid):
		code = 400
	case errors.Is(err, domain.ErrOnlineForbidden):
		code = 403
	case errors.Is(err, domain.ErrOnlineConflict):
		code = 409
	}
	onlineJSON(w, code, map[string]string{"error": http.StatusText(code)})
}
func (h *DriverOnlineHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if h == nil {
		onlineJSON(w, 503, nil)
		return
	}
	if strings.HasPrefix(r.URL.Path, "/internal/v1/mqtt/") {
		h.broker(w, r)
		return
	}
	if h == nil || h.Verifier == nil || h.Online == nil {
		onlineJSON(w, 503, nil)
		return
	}
	headers := r.Header.Values("Authorization")
	if len(headers) != 1 {
		onlineJSON(w, 401, nil)
		return
	}
	parts := strings.Fields(headers[0])
	if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") {
		onlineJSON(w, 401, nil)
		return
	}
	driver, err := h.Verifier.VerifyDriver(r.Context(), parts[1])
	if err != nil {
		onlineJSON(w, 401, nil)
		return
	}
	if !domain.ValidInternalUUID(driver) {
		onlineJSON(w, 401, nil)
		return
	}
	switch r.Method + " " + r.URL.Path {
	case "POST /api/v1/drivers/me/online":
		var q struct {
			VehicleID string `json:"vehicle_id"`
		}
		if !onlineBody(w, r, &q) {
			onlineJSON(w, 400, nil)
			return
		}
		result, err := h.Online.Online(r.Context(), parts[1], driver, q.VehicleID)
		if err != nil {
			onlineError(w, err)
			return
		}
		onlineJSON(w, 200, result)
	case "GET /api/v1/drivers/me/online-session":
		ids := r.URL.Query()["online_session_id"]
		if len(ids) != 1 {
			onlineJSON(w, 400, nil)
			return
		}
		result, err := h.Online.Renew(r.Context(), parts[1], driver, ids[0])
		if err != nil {
			onlineError(w, err)
			return
		}
		onlineJSON(w, 200, result)
	case "POST /api/v1/drivers/me/offline":
		var q struct {
			ID string `json:"online_session_id"`
		}
		if !onlineBody(w, r, &q) {
			onlineJSON(w, 400, nil)
			return
		}
		if err := h.Online.Offline(r.Context(), driver, q.ID); err != nil {
			onlineError(w, err)
			return
		}
		onlineJSON(w, 204, nil)
	default:
		onlineJSON(w, 405, nil)
	}
}
func (h *DriverOnlineHandler) broker(w http.ResponseWriter, r *http.Request) {
	if h == nil || h.Online == nil || len(h.BrokerSecret) < 16 {
		onlineJSON(w, 503, map[string]string{"result": "deny"})
		return
	}
	if r.Method != "POST" {
		onlineJSON(w, 405, map[string]string{"result": "deny"})
		return
	}
	expected := "Bearer " + h.BrokerSecret
	if subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), []byte(expected)) != 1 {
		onlineJSON(w, 401, map[string]string{"result": "deny"})
		return
	}
	var q struct {
		Username string          `json:"username"`
		ClientID string          `json:"clientid"`
		Password string          `json:"password"`
		Action   string          `json:"action"`
		Topic    string          `json:"topic"`
		Retain   json.RawMessage `json:"retain"`
		QoS      json.RawMessage `json:"qos"`
	}
	if !onlineBody(w, r, &q) {
		onlineJSON(w, 400, map[string]string{"result": "deny"})
		return
	}
	if !strings.HasPrefix(q.ClientID, "hopon-driver-") {
		onlineJSON(w, 200, map[string]string{"result": "ignore"})
		return
	}
	allowed := false
	switch r.URL.Path {
	case "/internal/v1/mqtt/authenticate":
		allowed = h.Online.AuthenticateMQTT(r.Context(), q.Username, q.ClientID, q.Password)
	case "/internal/v1/mqtt/authorize":
		plain := string(q.Retain)
		notRetained := plain == "" || plain == "false" || plain == `"false"` || plain == "0" || plain == `"0"`
		allowed = notRetained && h.Online.AuthorizeMQTT(r.Context(), q.Username, q.ClientID, q.Action, q.Topic)
	default:
		onlineJSON(w, 404, map[string]string{"result": "deny"})
		return
	}
	result := "deny"
	if allowed {
		result = "allow"
	}
	onlineJSON(w, 200, map[string]any{"result": result, "is_superuser": false})
}
