package main

import (
	"context"
	"log/slog"
	"os"
	"os/signal"
	"testing"
)

func TestServePublicMCPFixture(t *testing.T) {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
	defer cancel()
	if err := runMCPPublic(ctx, slog.New(slog.NewTextHandler(os.Stderr, nil)), fixtureRegistry(t)); err != nil {
		t.Fatal(err)
	}
}
