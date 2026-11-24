package main

import (
	"context"
	"log"
	"os"
	"os/signal"
	"syscall"

	"hopon-location-matching-service/internal/bootstrap"
)

func main() {
	ctx, stop := signal.NotifyContext(
		context.Background(),
		os.Interrupt,
		syscall.SIGTERM,
	)
	defer stop()

	if err := bootstrap.RunWorker(ctx); err != nil {
		log.Fatal(err)
	}
}
