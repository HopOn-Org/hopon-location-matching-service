package websocket

import (
	"context"
	"encoding/json"
	"errors"
	ws "github.com/gorilla/websocket"
	"golang.org/x/time/rate"
	"hopon-location-matching-service/internal/application/ports"
	"hopon-location-matching-service/internal/application/usecase"
	"hopon-location-matching-service/internal/domain"
	"log/slog"
	"net/http"
	"strings"
	"sync/atomic"
	"time"
)

type DriverOfferHandler struct {
	DispatchWake interface {
		Wake(context.Context, string) error
	}
	Verifier       DriverTokenVerifier
	Offers         *usecase.DriverOffers
	Events         ports.DriverOfferEvents
	AllowedOrigins map[string]bool
	Context        context.Context
	Logger         *slog.Logger
	active         atomic.Int32
}

func (h *DriverOfferHandler) originAllowed(r *http.Request) bool {
	o := r.Header.Get("Origin")
	return o == "" || h.AllowedOrigins[o]
}

func bearerToken(header string) string {
	p := strings.Fields(header)
	if len(p) != 2 || !strings.EqualFold(p[0], "Bearer") {
		return ""
	}
	return p[1]
}

func offerMessage(typ string, fields map[string]string) []byte {
	m := map[string]string{"type": typ}
	for k, v := range fields {
		m[k] = v
	}
	b, _ := json.Marshal(m)
	return b
}

func (h *DriverOfferHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if h == nil || h.Verifier == nil || h.Offers == nil || h.Events == nil {
		http.Error(w, "service unavailable", 503)
		return
	}
	log := h.Logger
	if log == nil {
		log = slog.Default()
	}
	if r.URL.RawQuery != "" {
		http.Error(w, "query parameters are not supported", 400)
		return
	}
	if !h.originAllowed(r) {
		log.WarnContext(r.Context(), "Driver offer WebSocket rejected", "reason", "origin_not_allowed")
		http.Error(w, "origin forbidden", 403)
		return
	}
	if h.active.Add(1) > 1000 {
		h.active.Add(-1)
		http.Error(w, "connection capacity reached", 503)
		return
	}
	defer h.active.Add(-1)
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	if h.Context != nil {
		stop := context.AfterFunc(h.Context, cancel)
		defer stop()
	}
	rawToken := bearerToken(r.Header.Get("Authorization"))
	verifyCtx, verifyCancel := context.WithTimeout(ctx, 4*time.Second)
	driver, err := h.Verifier.VerifyDriver(verifyCtx, rawToken)
	verifyCancel()
	if err != nil || !domain.ValidInternalUUID(driver) {
		log.WarnContext(ctx, "Driver offer WebSocket rejected", "reason", "driver_authentication_failed")
		http.Error(w, "unauthorized", 401)
		return
	}
	events, stop, err := h.Events.Subscribe(ctx, driver)
	if err != nil {
		log.WarnContext(ctx, "Driver offer WebSocket rejected", "reason", "subscription_failed", "driver_id", driver)
		http.Error(w, "subscription unavailable", 503)
		return
	}
	defer stop()
	u := ws.Upgrader{ReadBufferSize: 1024, WriteBufferSize: 1024, HandshakeTimeout: 5 * time.Second, CheckOrigin: h.originAllowed}
	conn, err := u.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	defer conn.Close()
	log.InfoContext(ctx, "Driver offer WebSocket connected", "driver_id", driver)
	defer log.Info("Driver offer WebSocket disconnected", "driver_id", driver)
	stopClose := context.AfterFunc(ctx, func() { conn.Close() })
	defer stopClose()
	conn.SetReadLimit(4096)
	_ = conn.SetReadDeadline(time.Now().Add(60 * time.Second))
	conn.SetPongHandler(func(string) error { return conn.SetReadDeadline(time.Now().Add(60 * time.Second)) })
	out := make(chan []byte, 16)
	done := make(chan struct{})

	go func() {
		defer close(done)
		defer cancel()
		defer conn.Close()
		ping := time.NewTicker(20 * time.Second)
		defer ping.Stop()
		reconcile := time.NewTicker(5 * time.Second)
		defer reconcile.Stop()
		write := func(payload []byte) bool {
			vctx, vcancel := context.WithTimeout(ctx, 4*time.Second)
			id, e := h.Verifier.VerifyDriver(vctx, rawToken)
			vcancel()
			if e != nil || id != driver {
				return false
			}
			_ = conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
			return conn.WriteMessage(ws.TextMessage, payload) == nil
		}
		lastOffer, lastAssignment := "", ""
		replay := func() bool {
			qctx, qcancel := context.WithTimeout(ctx, 3*time.Second)
			defer qcancel()
			o, e := h.Offers.Current(qctx, driver)
			if e != nil {
				return false
			}
			if o != nil {
				if lastOffer != o.OfferID {
					b, _ := json.Marshal(struct {
						Type  string           `json:"type"`
						Offer domain.RideOffer `json:"offer"`
					}{"ride.offer", *o})
					if !write(b) {
						return false
					}
					lastOffer = o.OfferID
					log.InfoContext(ctx, "Driver ride offer sent", "driver_id", driver, "ride_id", o.RideID, "offer_id", o.OfferID)
				}
			} else if lastOffer != "" {
				if !write(offerMessage("ride.offer.none", nil)) {
					return false
				}
				lastOffer = ""
			}
			a, e := h.Offers.Assignment(qctx, driver)
			if e != nil {
				return false
			}
			if a != nil {
				key := a.RideID + ":" + a.Status
				if key != lastAssignment {
					typ := "ride.offer.pending"
					if a.Status == "ABORTED" {
						typ = "ride.cancelled"
					}
					if a.Status == "COMPLETED" {
						typ = "ride.completed"
					}
					if a.Status == "CONFIRMED" {
						typ = "ride.assigned"
					}
					if !write(offerMessage(typ, map[string]string{"ride_id": a.RideID, "offer_id": a.OfferID})) {
						return false
					}
					lastAssignment = key
				}
			}
			return true
		}
		if !replay() {
			return
		}
		for {
			select {
			case <-ctx.Done():
				return
			case payload := <-out:
				if !write(payload) {
					return
				}
			case _, ok := <-events:
				if !ok || !replay() {
					return
				}
			case <-reconcile.C:
				if !replay() {
					return
				}
			case <-ping.C:
				id, e := h.Verifier.VerifyDriver(ctx, rawToken)
				if e != nil || id != driver {
					return
				}
				_ = conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
				if conn.WriteMessage(ws.PingMessage, nil) != nil {
					return
				}
			}
		}
	}()
	send := func(b []byte) bool {
		select {
		case out <- b:
			return true
		case <-ctx.Done():
			return false
		default:
			cancel()
			return false
		}
	}
	limiter := rate.NewLimiter(rate.Every(time.Second), 5)
	for {
		kind, b, e := conn.ReadMessage()
		if e != nil {
			break
		}
		if kind != ws.TextMessage || !limiter.Allow() {
			break
		}
		id, e := h.Verifier.VerifyDriver(ctx, rawToken)
		if e != nil || id != driver {
			break
		}
		var in struct {
			Type    string `json:"type"`
			RideID  string `json:"ride_id"`
			OfferID string `json:"offer_id"`
		}
		if json.Unmarshal(b, &in) != nil {
			if !send(offerMessage("ride.offer.error", map[string]string{"error": "invalid_json"})) {
				break
			}
			continue
		}
		if in.Type != "ride.offer.accept" && in.Type != "ride.offer.reject" {
			if !send(offerMessage("ride.offer.error", map[string]string{"error": "unknown_message"})) {
				break
			}
			continue
		}
		opCtx, opCancel := context.WithTimeout(ctx, 8*time.Second)
		e = h.Offers.Decide(opCtx, driver, in.RideID, in.OfferID, in.Type == "ride.offer.accept")
		opCancel()
		if e == nil && in.Type == "ride.offer.reject" && h.DispatchWake != nil {
			wakeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
			_ = h.DispatchWake.Wake(wakeCtx, in.RideID)
			cancel()
		}
		typ := "ride.offer.rejected"
		fields := map[string]string{"ride_id": in.RideID, "offer_id": in.OfferID}
		if errors.Is(e, domain.ErrAssignmentPending) {
			typ = "ride.offer.pending"
		} else if e != nil {
			typ = "ride.offer.error"
			fields["error"] = "offer_unavailable_or_failed"
			if errors.Is(e, domain.ErrOfferUnavailable) || errors.Is(e, domain.ErrOfferNotOwner) {
				fields["error"] = "offer_unavailable"
			}
		} else if in.Type == "ride.offer.accept" {
			typ = "ride.offer.accepted"
		}
		if !send(offerMessage(typ, fields)) {
			break
		}
	}
	cancel()
	conn.Close()
	<-done
}
