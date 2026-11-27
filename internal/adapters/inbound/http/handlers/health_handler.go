package handlers

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	goredis "github.com/redis/go-redis/v9"
)

type HealthHandler struct {
	redisClient *goredis.Client
}

func NewHealthHandler(
	redisClient *goredis.Client,
) *HealthHandler {
	return &HealthHandler{
		redisClient: redisClient,
	}
}

func (h *HealthHandler) Health(
	w http.ResponseWriter,
	r *http.Request,
) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(
		map[string]string{"status": "ok"},
	)
}

func (h *HealthHandler) Ready(
	w http.ResponseWriter,
	r *http.Request,
) {
	ctx, cancel := context.WithTimeout(
		r.Context(),
		2*time.Second,
	)
	defer cancel()

	if err := h.redisClient.Ping(ctx).Err(); err != nil {
		jsonError(
			w,
			http.StatusServiceUnavailable,
			"not ready",
		)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(
		map[string]string{"status": "ready"},
	)
}
