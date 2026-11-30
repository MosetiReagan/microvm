package main

import (
	"context"
	"encoding/json"
	"github.com/microvm-registry/microvm-registry/internal/api"
	"github.com/microvm-registry/microvm-registry/internal/database"
	"github.com/microvm-registry/microvm-registry/internal/storage"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	db, err := database.Open(ctx, os.Getenv("MVR_DATABASE_URL"))
	if err != nil {
		slog.Error("database startup failed", "error", err)
		os.Exit(1)
	}
	defer db.Close()
	store, err := storage.NewFilesystem(os.Getenv("MVR_STORAGE_DIR"))
	if err != nil {
		slog.Error("storage startup failed", "error", err)
		os.Exit(1)
	}
	targets := map[string]string{}
	if err := json.Unmarshal([]byte(os.Getenv("MVR_REPLICATION_TARGETS")), &targets); err != nil {
		slog.Error("replication targets required", "error", err)
		os.Exit(2)
	}
	s := api.New(api.Config{Database: db, Storage: store, ReplicationTargets: targets})
	s.RunBackground(ctx)
}
