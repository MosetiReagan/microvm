package main

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"flag"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/microvm-registry/microvm-registry/internal/api"
	"github.com/microvm-registry/microvm-registry/internal/auth"
	"github.com/microvm-registry/microvm-registry/internal/config"
	"github.com/microvm-registry/microvm-registry/internal/database"
	"github.com/microvm-registry/microvm-registry/internal/storage"
)

func main() {
	configPath := flag.String("config", "", "optional JSON environment-name settings")
	migrate := flag.Bool("migrate", false, "apply checksummed migrations and exit")
	initStorage := flag.Bool("init-storage", false, "initialize private storage directories and exit")
	bootstrap := flag.Bool("bootstrap", false, "create a new bootstrap token, print once and exit")
	flag.Parse()
	if err := config.Load(*configPath); err != nil {
		slog.Error("configuration load failed", "error", err)
		os.Exit(2)
	}
	if *initStorage {
		if _, err := storage.NewFilesystem(env("MVR_STORAGE_DIR", "./data")); err != nil {
			slog.Error("storage initialization failed", "error", err)
			os.Exit(1)
		}
		return
	}

	logger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))
	slog.SetDefault(logger)
	databaseURL := env("MVR_DATABASE_URL", "postgresql:///microvm_registry?host=/var/run/postgresql")
	root := env("MVR_STORAGE_DIR", "./data")
	address := env("MVR_LISTEN_ADDR", ":8080")
	startup, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	db, err := database.Open(startup, databaseURL)
	if err != nil {
		logger.Error("database startup failed", "error", err)
		os.Exit(1)
	}
	defer db.Close()
	if *migrate {
		return
	}
	if *bootstrap {
		token, err := auth.CreateToken()
		if err == nil {
			err = db.EnsureBootstrapToken(startup, token)
		}
		if err != nil {
			slog.Error("bootstrap failed", "error", err)
			os.Exit(1)
		}
		os.Stdout.WriteString(token + "\n")
		return
	}
	if err := db.EnsureBootstrapToken(startup, os.Getenv("MVR_BOOTSTRAP_TOKEN")); err != nil {
		logger.Error("bootstrap token registration failed", "error", err)
		os.Exit(1)
	}
	store, err := storage.NewFilesystem(root)
	if err != nil {
		logger.Error("storage startup failed", "error", err)
		os.Exit(1)
	}
	maxBytes := int64(64 << 30)
	if value := os.Getenv("MVR_MAX_BUNDLE_BYTES"); value != "" {
		parsed, e := strconv.ParseInt(value, 10, 64)
		if e != nil || parsed < 1 {
			logger.Error("invalid MVR_MAX_BUNDLE_BYTES")
			os.Exit(2)
		}
		maxBytes = parsed
	}
	trusted, err := trustedKeys(os.Getenv("MVR_TRUSTED_PUBLISHER_KEYS"))
	if err != nil {
		logger.Error("trusted publisher configuration is invalid", "error", err)
		os.Exit(2)
	}
	requireSignatures := strings.EqualFold(os.Getenv("MVR_REQUIRE_SIGNATURES"), "true")
	targets := map[string]string{}
	if raw := os.Getenv("MVR_REPLICATION_TARGETS"); raw != "" {
		if err := json.Unmarshal([]byte(raw), &targets); err != nil {
			logger.Error("invalid replication targets")
			os.Exit(2)
		}
	}
	handler := api.New(api.Config{Database: db, Storage: store, MaxBundleBytes: maxBytes, RequireSignatures: requireSignatures, TrustedPublishers: trusted, Logger: logger, ReplicationTargets: targets, WebDir: env("MVR_WEB_DIR", "web/dist")})
	server := &http.Server{Addr: address, Handler: handler.Handler(), ReadHeaderTimeout: 10 * time.Second, ReadTimeout: time.Hour, WriteTimeout: time.Hour, IdleTimeout: 2 * time.Minute, MaxHeaderBytes: 1 << 20}
	workerCtx, workerCancel := context.WithCancel(context.Background())
	defer workerCancel()
	workerDone := make(chan struct{})
	go func() {
		defer close(workerDone)
		if !strings.EqualFold(os.Getenv("MVR_EMBEDDED_WORKER"), "false") {
			handler.RunBackground(workerCtx)
		}
	}()
	go func() {
		logger.Info("registry listening", "address", address, "storage", store.Root(), "signature_policy_required", requireSignatures)
		if err := server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			logger.Error("http server failed", "error", err)
			os.Exit(1)
		}
	}()
	sigCtx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	<-sigCtx.Done()
	workerCancel()
	<-workerDone
	ctx, shutdown := context.WithTimeout(context.Background(), 30*time.Second)
	defer shutdown()
	if err := server.Shutdown(ctx); err != nil {
		logger.Error("graceful shutdown failed", "error", err)
		os.Exit(1)
	}
}

func env(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func trustedKeys(path string) (map[string]ed25519.PublicKey, error) {
	keys := map[string]ed25519.PublicKey{}
	if path == "" {
		return keys, nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var values map[string]string
	if err := json.Unmarshal(data, &values); err != nil {
		return nil, err
	}
	for id, encoded := range values {
		pub, err := base64.StdEncoding.DecodeString(encoded)
		if err != nil || len(pub) != ed25519.PublicKeySize {
			return nil, errors.New("each trusted publisher must have a valid base64 Ed25519 public key")
		}
		keys[id] = ed25519.PublicKey(pub)
	}
	return keys, nil
}
