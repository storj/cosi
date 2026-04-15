// Copyright (C) 2026 Storj Labs, Inc.
// See LICENSE for copying information.

package main

import (
	"context"
	"fmt"
	"log/slog"
	"net"
	"net/url"
	"os"
	"os/signal"
	"syscall"

	"google.golang.org/grpc"
	cosi "sigs.k8s.io/container-object-storage-interface-spec"

	"storj.io/storj-cosi/pkg/driver"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(1)
	}
}

func run() error {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{
		Level: slog.LevelInfo,
	}))

	apiKey := os.Getenv("STORJ_API_KEY")
	if apiKey == "" {
		return fmt.Errorf("STORJ_API_KEY environment variable is required")
	}

	projectID := os.Getenv("STORJ_PROJECT_ID")
	if projectID == "" {
		return fmt.Errorf("STORJ_PROJECT_ID environment variable is required")
	}

	satelliteURL := os.Getenv("STORJ_SATELLITE_URL")
	if satelliteURL == "" {
		satelliteURL = "https://us1.storj.io"
	}

	satelliteAddress := os.Getenv("STORJ_SATELLITE_ADDRESS")
	if satelliteAddress == "" {
		return fmt.Errorf("STORJ_SATELLITE_ADDRESS environment variable is required")
	}

	authService := os.Getenv("STORJ_AUTH_SERVICE")
	if authService == "" {
		authService = "auth.storjshare.io:7777"
	}

	s3Endpoint := os.Getenv("STORJ_S3_ENDPOINT")
	if s3Endpoint == "" {
		s3Endpoint = "https://gateway.storjshare.io"
	}

	cosiEndpoint := os.Getenv("COSI_ENDPOINT")
	if cosiEndpoint == "" {
		cosiEndpoint = "unix:///var/lib/cosi/cosi.sock"
	}

	u, err := url.Parse(cosiEndpoint)
	if err != nil {
		return fmt.Errorf("parsing COSI_ENDPOINT: %w", err)
	}
	if u.Scheme != "unix" {
		return fmt.Errorf("unsupported COSI_ENDPOINT scheme %q; only unix:// is supported", u.Scheme)
	}
	socketPath := u.Path

	// Remove stale socket file if present.
	if err := os.Remove(socketPath); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("removing stale socket %s: %w", socketPath, err)
	}

	storjClient := driver.NewRealStorjClient(satelliteURL, satelliteAddress, apiKey, projectID, authService)

	identityServer := &driver.IdentityServer{}
	provisionerServer := driver.NewProvisionerServer(storjClient, s3Endpoint, logger)

	grpcServer := grpc.NewServer()
	cosi.RegisterIdentityServer(grpcServer, identityServer)
	cosi.RegisterProvisionerServer(grpcServer, provisionerServer)

	listener, err := net.Listen("unix", socketPath)
	if err != nil {
		return fmt.Errorf("listening on %s: %w", socketPath, err)
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	go func() {
		<-ctx.Done()
		logger.Info("shutting down gRPC server")
		grpcServer.GracefulStop()
	}()

	logger.Info("starting Storj COSI driver",
		"socket", socketPath,
		"driver", driver.DriverName)

	return grpcServer.Serve(listener)
}
