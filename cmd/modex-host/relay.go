package main

import (
	"context"
	"errors"
	"os"
	"os/signal"
	"syscall"

	"github.com/warmdev/modex/internal/relayclient"
)

func runRelayConnector(configPath string) error {
	cfg, err := relayclient.LoadConfig(configPath)
	if err != nil {
		return err
	}
	client, err := relayclient.New(cfg)
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	err = client.Run(ctx)
	if errors.Is(err, context.Canceled) {
		return nil
	}
	return err
}
