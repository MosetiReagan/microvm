package main

import (
	"context"
	"encoding/json"
	"flag"
	"github.com/microvm-registry/microvm-registry/internal/agent"
	"github.com/microvm-registry/microvm-registry/internal/backend"
	"github.com/microvm-registry/microvm-registry/internal/cache"
	"github.com/microvm-registry/microvm-registry/internal/compatibility"
	"github.com/microvm-registry/microvm-registry/pkg/client"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"time"
)

func main() {
	url := flag.String("url", os.Getenv("MVR_URL"), "registry URL")
	profilePath := flag.String("profile", "", "host profile JSON (simulated profiles must state source=simulated)")
	id := flag.String("id", "", "registered host ID for observed Linux capability detection")
	dir := flag.String("cache", "./host-cache", "private cache directory")
	quota := flag.Int64("quota", 20<<30, "cache quota bytes")
	once := flag.Bool("once", false, "process at most one transfer")
	require := flag.Bool("require-signatures", true, "require current trusted publisher signatures")
	rate := flag.Int64("bytes-per-second", 0, "download rate limit; zero is unlimited")
	flag.Parse()
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	var profile compatibility.HostProfile
	var err error
	if *profilePath != "" {
		b, e := os.ReadFile(*profilePath)
		err = e
		if e == nil {
			err = json.Unmarshal(b, &profile)
		}
	} else {
		profile, err = backend.ObserveLinux(*id)
	}
	if err != nil || profile.ID == "" || profile.Source != "observed" && profile.Source != "simulated" {
		logger.Error("valid host profile required", "error", err)
		os.Exit(2)
	}
	c, err := cache.Open(*dir, *quota)
	if err != nil {
		logger.Error("cache startup failed", "error", err)
		os.Exit(1)
	}
	defer c.Close()
	c.BytesPerSecond = *rate
	a := agent.Agent{Client: client.New(*url, os.Getenv("MVR_TOKEN")), Cache: c, Profile: profile, RequireSignatures: *require}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	for {
		worked, err := a.Once(ctx)
		if err != nil {
			logger.Error("agent operation failed", "host", profile.ID, "source", profile.Source, "error", err)
			if *once {
				os.Exit(1)
			}
		}
		if *once {
			return
		}
		if worked && err == nil {
			continue
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(3 * time.Second):
		}
	}
}
