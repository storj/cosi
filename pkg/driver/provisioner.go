// Copyright (C) 2026 Storj Labs, Inc.
// See LICENSE for copying information.

package driver

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	cosi "sigs.k8s.io/container-object-storage-interface-spec"

	"storj.io/uplink"
)

// S3 credential key constants following the COSI convention.
const (
	S3Protocol        = "s3"
	S3Region          = "region"
	S3Endpoint        = "endpoint"
	S3AccessKeyID     = "accessKeyID"
	S3AccessSecretKey = "accessSecretKey"
)

// ProvisionerServer implements cosi.ProvisionerServer.
type ProvisionerServer struct {
	cosi.UnimplementedProvisionerServer

	client     StorjClient
	s3Endpoint string
	logger     *slog.Logger
}

// NewProvisionerServer creates a new ProvisionerServer.
func NewProvisionerServer(client StorjClient, s3Endpoint string, logger *slog.Logger) *ProvisionerServer {
	return &ProvisionerServer{
		client:     client,
		s3Endpoint: s3Endpoint,
		logger:     logger,
	}
}

// DriverCreateBucket creates a new bucket. Idempotent.
func (s *ProvisionerServer) DriverCreateBucket(ctx context.Context, req *cosi.DriverCreateBucketRequest) (*cosi.DriverCreateBucketResponse, error) {
	s.logger.InfoContext(ctx, "creating bucket", "name", req.GetName())

	err := s.client.EnsureBucket(ctx, req.GetName())
	if err != nil {
		s.logger.ErrorContext(ctx, "failed to create bucket", "name", req.GetName(), "error", err)
		return nil, status.Errorf(codes.Internal, "ensure bucket %q: %v", req.GetName(), err)
	}

	return &cosi.DriverCreateBucketResponse{
		BucketId: req.GetName(),
	}, nil
}

// DriverDeleteBucket deletes a bucket. Idempotent (returns OK if already gone).
func (s *ProvisionerServer) DriverDeleteBucket(ctx context.Context, req *cosi.DriverDeleteBucketRequest) (*cosi.DriverDeleteBucketResponse, error) {
	s.logger.InfoContext(ctx, "deleting bucket", "bucket_id", req.GetBucketId())

	err := s.client.DeleteBucket(ctx, req.GetBucketId())
	if err != nil {
		if errors.Is(err, uplink.ErrBucketNotFound) {
			return &cosi.DriverDeleteBucketResponse{}, nil
		}
		if errors.Is(err, uplink.ErrBucketNotEmpty) {
			return nil, status.Errorf(codes.FailedPrecondition, "bucket %q is not empty", req.GetBucketId())
		}
		s.logger.ErrorContext(ctx, "failed to delete bucket", "bucket_id", req.GetBucketId(), "error", err)
		return nil, status.Errorf(codes.Internal, "delete bucket %q: %v", req.GetBucketId(), err)
	}

	return &cosi.DriverDeleteBucketResponse{}, nil
}

// DriverGrantBucketAccess grants S3-compatible access to a bucket.
func (s *ProvisionerServer) DriverGrantBucketAccess(ctx context.Context, req *cosi.DriverGrantBucketAccessRequest) (*cosi.DriverGrantBucketAccessResponse, error) {
	s.logger.InfoContext(ctx, "granting bucket access",
		"bucket_id", req.GetBucketId(),
		"name", req.GetName(),
		"auth_type", req.GetAuthenticationType())

	if req.GetAuthenticationType() != cosi.AuthenticationType_Key {
		return nil, status.Errorf(codes.InvalidArgument,
			"unsupported authentication type %v; only Key is supported", req.GetAuthenticationType())
	}

	perm := uplink.FullPermission()
	if expiry, ok := req.GetParameters()["expiry"]; ok {
		d, err := parseDuration(expiry)
		if err != nil {
			return nil, status.Errorf(codes.InvalidArgument, "invalid expiry %q: %v", expiry, err)
		}
		perm.NotAfter = time.Now().Add(d)
		s.logger.InfoContext(ctx, "setting access expiry", "expiry", expiry, "not_after", perm.NotAfter)
	}

	accessGrantName, creds, err := s.client.CreateAccessKey(ctx, req.GetName(), req.GetBucketId(), perm)
	if err != nil {
		s.logger.ErrorContext(ctx, "failed to create access key", "bucket_id", req.GetBucketId(), "error", err)
		return nil, status.Errorf(codes.Internal, "create access key for bucket %q: %v", req.GetBucketId(), err)
	}

	endpoint := creds.Endpoint
	if endpoint == "" {
		endpoint = s.s3Endpoint
	}

	return &cosi.DriverGrantBucketAccessResponse{
		AccountId: accessGrantName,
		Credentials: map[string]*cosi.CredentialDetails{
			S3Protocol: {
				Secrets: map[string]string{
					S3Endpoint:        endpoint,
					S3Region:          "us-1",
					S3AccessKeyID:     creds.AccessKeyID,
					S3AccessSecretKey: creds.SecretKey,
				},
			},
		},
	}, nil
}

// parseDuration parses a duration string that supports days (e.g. "30d") and hours (e.g. "24h"),
// as well as standard Go duration strings (e.g. "2h30m").
func parseDuration(s string) (time.Duration, error) {
	s = strings.TrimSpace(s)
	if strings.HasSuffix(s, "d") {
		days, err := strconv.Atoi(strings.TrimSuffix(s, "d"))
		if err != nil || days <= 0 {
			return 0, fmt.Errorf("invalid day value: %q", s)
		}
		return time.Duration(days) * 24 * time.Hour, nil
	}
	d, err := time.ParseDuration(s)
	if err != nil {
		return 0, fmt.Errorf("invalid duration: %q", s)
	}
	if d <= 0 {
		return 0, fmt.Errorf("duration must be positive: %q", s)
	}
	return d, nil
}

// DriverRevokeBucketAccess revokes bucket access by deleting the API key.
func (s *ProvisionerServer) DriverRevokeBucketAccess(ctx context.Context, req *cosi.DriverRevokeBucketAccessRequest) (*cosi.DriverRevokeBucketAccessResponse, error) {
	s.logger.InfoContext(ctx, "revoking bucket access", "account_id", req.GetAccountId())

	err := s.client.DeleteAccessKey(ctx, req.GetAccountId())
	if err != nil {
		s.logger.ErrorContext(ctx, "failed to delete access key", "account_id", req.GetAccountId(), "error", err)
		return nil, status.Errorf(codes.Internal, "delete access key %q: %v", req.GetAccountId(), err)
	}

	return &cosi.DriverRevokeBucketAccessResponse{}, nil
}
