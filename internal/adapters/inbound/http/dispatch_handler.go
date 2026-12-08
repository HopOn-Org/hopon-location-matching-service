package http

import (
	"encoding/json"
	"errors"
	"hopon-location-matching-service/internal/application/usecase"
	"hopon-location-matching-service/internal/domain"
	"io"
	"net/http"
)

// DispatchHandler must be registered behind the RIDE_SERVICE JWT guard.
type DispatchHandler struct{ Dispatch *usecase.DispatchRides }

func (h *DispatchHandler) Start(w http.ResponseWriter, r *http.Request) {
	if h == nil || h.Dispatch == nil {
		http.Error(w, "service unavailable", 503)
		return
	}
	var q domain.MatchDispatchRequest
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16384))
	d.DisallowUnknownFields()
	if err := d.Decode(&q); err != nil {
		http.Error(w, "invalid request", 400)
		return
	}
	var extra any
	if !errors.Is(d.Decode(&extra), io.EOF) {
		http.Error(w, "trailing JSON", 400)
		return
	}
	if key := r.Header.Get("Idempotency-Key"); key != "" && key != q.RideID {
		http.Error(w, "idempotency key mismatch", 400)
		return
	}
	created, err := h.Dispatch.Request(r.Context(), q)
	if err != nil {
		code := 503
		if errors.Is(err, domain.ErrDispatchInvalid) {
			code = 400
		}
		if errors.Is(err, domain.ErrDispatchConflict) {
			code = 409
		}
		http.Error(w, http.StatusText(code), code)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(202)
	_ = json.NewEncoder(w).Encode(map[string]any{"ride_id": q.RideID, "created": created, "status": "ACCEPTED"})
}
func (h *DispatchHandler) Cancel(w http.ResponseWriter, r *http.Request) {
	if h == nil || h.Dispatch == nil {
		http.Error(w, "service unavailable", 503)
		return
	}
	id := r.PathValue("rideId")
	if !domain.ValidInternalUUID(id) {
		http.Error(w, "invalid ride ID", 400)
		return
	}
	if err := h.Dispatch.Cancel(r.Context(), id); err != nil {
		http.Error(w, "cancellation unavailable", 503)
		return
	}
	w.WriteHeader(202)
}
