package bootstrap

import (
	goredis "github.com/redis/go-redis/v9"
	redisadapter "hopon-location-matching-service/internal/adapters/outbound/redis"
	rideadapter "hopon-location-matching-service/internal/adapters/outbound/ride"
	"hopon-location-matching-service/internal/application/usecase"
	"hopon-location-matching-service/internal/platform/config"
)

func newDriverOffers(client *goredis.Client, c config.OfferConfig) (*usecase.DriverOffers, *redisadapter.RideOfferRepository) {
	repo := redisadapter.NewRideOfferRepository(client, c.MaxGPSAge)
	u := usecase.NewDriverOffers(repo, redisadapter.NewReservationRepository(client), rideadapter.NewAssignmentClient(c.RideServiceURL, c.TokenURL, c.ClientID, c.ClientSecret), c.MaxGPSAge)
	return u, repo
}
