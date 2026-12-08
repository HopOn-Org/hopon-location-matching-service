package bootstrap

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	goredis "github.com/redis/go-redis/v9"
	httpadapter "hopon-location-matching-service/internal/adapters/inbound/http"
	"hopon-location-matching-service/internal/adapters/inbound/http/middleware"
	scheduleradapter "hopon-location-matching-service/internal/adapters/inbound/scheduler"
	h3adapter "hopon-location-matching-service/internal/adapters/outbound/h3"
	mapsadapter "hopon-location-matching-service/internal/adapters/outbound/maps"
	redisadapter "hopon-location-matching-service/internal/adapters/outbound/redis"
	rideadapter "hopon-location-matching-service/internal/adapters/outbound/ride"
	"hopon-location-matching-service/internal/application/usecase"
	"hopon-location-matching-service/internal/platform/auth"
	"hopon-location-matching-service/internal/platform/config"
	"log/slog"
	"net/http"
	"os"
	"time"
)

func dispatchHTTP(ctx context.Context, c *goredis.Client, o config.OfferConfig, d config.DispatchConfig) (http.Handler, error) {
	validator, err := auth.NewValidator(ctx, o.Issuer, o.JWKSURL, o.Audience, d.RideClientID)
	if err != nil {
		return nil, err
	}
	h := &httpadapter.DispatchHandler{Dispatch: &usecase.DispatchRides{Store: redisadapter.NewRedisDispatchRepository(c), SearchWindow: d.SearchWindow}}
	guard := func(next http.Handler) http.Handler {
		return middleware.Authenticate(validator)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			claims, ok := middleware.ClaimsFromContext(r.Context())
			if !ok || !claims.HasRoleForAudience("RIDE_SERVICE", o.Audience) {
				http.Error(w, "forbidden", 403)
				return
			}
			next.ServeHTTP(w, r)
		}))
	}
	mux := http.NewServeMux()
	mux.Handle("POST /internal/v1/matches", guard(http.HandlerFunc(h.Start)))
	mux.Handle("POST /internal/v1/matches/{rideId}/cancel", guard(http.HandlerFunc(h.Cancel)))
	return mux, nil
}
func dispatchWorker(c *goredis.Client, o config.OfferConfig, d config.DispatchConfig, resolution int, l *slog.Logger) (*scheduleradapter.DispatchWorker, error) {
	geo, err := h3adapter.NewIndexer(resolution)
	if err != nil {
		return nil, err
	}
	finder := usecase.NewFindMatchingDrivers(geo, redisadapter.NewNearbyDriverReader(c, o.Enabled), usecase.NearbySearchConfig{MaxRadiusMeters: d.SearchMaxRadius, MaxCells: d.SearchMaxCells, MaxCandidates: d.SearchMaxCandidates, MaxResults: d.SearchPoolLimit, Freshness: o.MaxGPSAge, QueryTimeout: d.SearchTimeout})
	repo := redisadapter.NewReservationRepository(c, o.Enabled)
	offers, offerRepo := newDriverOffers(c, o)
	rides := rideadapter.NewAssignmentClient(o.RideServiceURL, o.TokenURL, o.ClientID, o.ClientSecret)
	u := usecase.NewDispatchRides(redisadapter.NewRedisDispatchRepository(c), rides, finder, usecase.NewCalculatePickupETAs(mapsadapter.NewGoogleETAProvider(d.GoogleAPIKey, 4*time.Second)), usecase.NewRankMatchingDrivers(), usecase.NewReserveDriver(repo, d.LeaseTTL, o.MaxGPSAge), offers, repo, offerRepo)
	u.SearchWindow = d.SearchWindow
	u.RetryDelay = d.RetryDelay
	u.MaxAttempts = d.MaxAttempts
	u.CandidateLimit = d.CandidateLimit
	u.SearchPoolLimit = d.SearchPoolLimit
	u.RadiusMeters = d.RadiusMeters
	u.MaxGPSAge = o.MaxGPSAge
	host, _ := os.Hostname()
	var token [16]byte
	if _, err := rand.Read(token[:]); err != nil {
		return nil, err
	}
	return scheduleradapter.NewDispatchWorker(c, u.Store, u, l, fmt.Sprintf("%s-%s", host, hex.EncodeToString(token[:]))), nil
}
