package bootstrap

import (
	"context"
	"fmt"

	mqttadapter "hopon-location-matching-service/internal/adapters/inbound/mqtt"
	h3adapter "hopon-location-matching-service/internal/adapters/outbound/h3"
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

	geoIndexer, err := h3adapter.NewIndexer(cfg.H3Resolution)
	if err != nil {
		return fmt.Errorf("initialize H3 indexer: %w", err)
	}

	updateLocation := usecase.NewUpdateDriverLocation(
		geoIndexer,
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
	)

	return subscriber.Run(ctx)
}
