package bootstrap

import (
	"context"
	"fmt"

	mqttadapter "hopon-location-matching-service/internal/adapters/inbound/mqtt"
	h3adapter "hopon-location-matching-service/internal/adapters/outbound/h3"
	redisadapter "hopon-location-matching-service/internal/adapters/outbound/redis"
	"hopon-location-matching-service/internal/application/usecase"
	"hopon-location-matching-service/internal/platform/config"
	"hopon-location-matching-service/internal/platform/logger"
)

func RunWorker(ctx context.Context) error {

	cfg, err := config.LoadWorker()
	if err != nil {
		return fmt.Errorf("load worker configuration: %w", err)
	}

	log := logger.New()

	redisClient, err := redisadapter.NewClient(
		ctx,
		cfg.RedisURL,
	)
	if err != nil {
		return fmt.Errorf("initialize Redis: %w", err)
	}

	defer func() {
		if err := redisClient.Close(); err != nil {
			log.Warn(
				"Failed to close Redis client",
				"error", err,
			)
		}
	}()

	log.Info("Redis connected successfully")

	geoIndexer, err := h3adapter.NewIndexer(cfg.H3Resolution)
	if err != nil {
		return fmt.Errorf("initialize H3 indexer: %w", err)
	}

	stateRepo := redisadapter.NewDriverStateRepository(
		redisClient,
		cfg.RedisDriverTTL,
	)

	updateLocation := usecase.NewUpdateDriverLocation(
		geoIndexer,
		stateRepo,
	)

	locationHandler := mqttadapter.NewLocationHandler(
		log,
		updateLocation,
	)

	subscriber := mqttadapter.NewSubscriber(
		mqttadapter.Options{
			BrokerURL: cfg.MQTTBrokerURL,
			ClientID:  cfg.MQTTClientID,
			Username:  cfg.MQTTUsername,
			Password:  cfg.MQTTPassword,
			Topic:     cfg.MQTTTopic,
		},
		log,
		locationHandler,
	)

	log.Info(
		"Starting HopOn location worker",
		"h3_resolution", cfg.H3Resolution,
		"redis_driver_ttl", cfg.RedisDriverTTL.String(),
	)

	return subscriber.Run(ctx)
}
