package main

import (
	"context"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/skua/biocom/internal/bot"
	"github.com/skua/biocom/internal/cluster"
	"github.com/skua/biocom/internal/config"
	"github.com/skua/biocom/internal/elephant"
	"github.com/skua/biocom/internal/magpie"
)

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{
		Level: slog.LevelInfo,
	}))
	slog.SetDefault(logger)

	logger.Info("BIOCOM initializing...")

	cfg, err := config.Load(logger)
	if err != nil {
		logger.Error("Configuration error", "error", err)
		os.Exit(1)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	k8s, err := cluster.New()
	if err != nil {
		logger.Error("Cannot read the cluster", "error", err)
		os.Exit(1)
	}

	var arma *magpie.Client
	if u := os.Getenv("MAGPIE_REGISTRY"); u != "" {
		arma = &magpie.Client{Identity: os.Getenv("MAGPIE_IDENTITY"), Registry: u, TokenFile: os.Getenv("MAGPIE_TOKEN_FILE")}
	}

	var servers *elephant.Client
	if u := os.Getenv("ELEPHANT_URL"); u != "" {
		servers = &elephant.Client{URL: u, TokenFile: os.Getenv("ELEPHANT_TOKEN_FILE")}
	}

	// Create and start bot
	b, err := bot.New(cfg, k8s, arma, servers, logger)
	if err != nil {
		logger.Error("Failed to create bot", "error", err)
		os.Exit(1)
	}

	if err := b.Start(ctx); err != nil {
		logger.Error("Failed to start bot", "error", err)
		os.Exit(1)
	}

	logger.Info("BIOCOM operational")

	// Config file watcher for live reloads
	go func() {
		if err := cfg.WatchFile(ctx); err != nil {
			logger.Error("Config file watcher failed", "error", err)
		}
	}()

	// Wait for shutdown signal
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGINT, syscall.SIGTERM)
	<-stop

	logger.Info("Shutdown signal received")

	if err := b.Stop(); err != nil {
		logger.Error("Error during shutdown", "error", err)
	}

	logger.Info("BIOCOM shutdown complete")
}
