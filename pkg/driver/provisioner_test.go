// Copyright (C) 2026 Storj Labs, Inc.
// See LICENSE for copying information.

package driver

import (
	"context"
	"fmt"
	"log/slog"
	"testing"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	cosi "sigs.k8s.io/container-object-storage-interface-spec"

	"storj.io/uplink"
	"storj.io/uplink/edge"
)

// mockStorjClient implements StorjClient for testing.
type mockStorjClient struct {
	createAccessKeyFn func(ctx context.Context, name string, bucket string, perm uplink.Permission) (string, *edge.Credentials, error)
	deleteAccessKeyFn func(ctx context.Context, grantName string) error
	ensureBucketFn    func(ctx context.Context, name string) error
	deleteBucketFn    func(ctx context.Context, name string) error
}

func (m *mockStorjClient) CreateAccessKey(ctx context.Context, name string, bucket string, perm uplink.Permission) (string, *edge.Credentials, error) {
	if m.createAccessKeyFn != nil {
		return m.createAccessKeyFn(ctx, name, bucket, perm)
	}
	return "test-key-id", &edge.Credentials{}, nil
}

func (m *mockStorjClient) DeleteAccessKey(ctx context.Context, grantName string) error {
	if m.deleteAccessKeyFn != nil {
		return m.deleteAccessKeyFn(ctx, grantName)
	}
	return nil
}

func (m *mockStorjClient) EnsureBucket(ctx context.Context, name string) error {
	if m.ensureBucketFn != nil {
		return m.ensureBucketFn(ctx, name)
	}
	return nil
}

func (m *mockStorjClient) DeleteBucket(ctx context.Context, name string) error {
	if m.deleteBucketFn != nil {
		return m.deleteBucketFn(ctx, name)
	}
	return nil
}

func testLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(&discardWriter{}, nil))
}

type discardWriter struct{}

func (d *discardWriter) Write(p []byte) (int, error) { return len(p), nil }

func TestDriverCreateBucket_Success(t *testing.T) {
	mock := &mockStorjClient{}
	srv := NewProvisionerServer(mock, "https://gw.example.com", testLogger())

	resp, err := srv.DriverCreateBucket(context.Background(), &cosi.DriverCreateBucketRequest{
		Name: "test-bucket",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if resp.BucketId != "test-bucket" {
		t.Fatalf("expected bucket_id %q, got %q", "test-bucket", resp.BucketId)
	}
}

func TestDriverCreateBucket_InternalError(t *testing.T) {
	mock := &mockStorjClient{
		ensureBucketFn: func(_ context.Context, _ string) error {
			return fmt.Errorf("satellite unavailable")
		},
	}
	srv := NewProvisionerServer(mock, "https://gw.example.com", testLogger())

	_, err := srv.DriverCreateBucket(context.Background(), &cosi.DriverCreateBucketRequest{
		Name: "test-bucket",
	})
	if err == nil {
		t.Fatal("expected error, got nil")
	}
	if s, ok := status.FromError(err); !ok || s.Code() != codes.Internal {
		t.Fatalf("expected Internal error, got %v", err)
	}
}

func TestDriverDeleteBucket_Success(t *testing.T) {
	mock := &mockStorjClient{}
	srv := NewProvisionerServer(mock, "https://gw.example.com", testLogger())

	_, err := srv.DriverDeleteBucket(context.Background(), &cosi.DriverDeleteBucketRequest{
		BucketId: "test-bucket",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestDriverDeleteBucket_NotFound_Idempotent(t *testing.T) {
	mock := &mockStorjClient{
		deleteBucketFn: func(_ context.Context, _ string) error {
			return uplink.ErrBucketNotFound
		},
	}
	srv := NewProvisionerServer(mock, "https://gw.example.com", testLogger())

	_, err := srv.DriverDeleteBucket(context.Background(), &cosi.DriverDeleteBucketRequest{
		BucketId: "gone-bucket",
	})
	if err != nil {
		t.Fatalf("expected idempotent success for not-found, got: %v", err)
	}
}

func TestDriverDeleteBucket_NotEmpty(t *testing.T) {
	mock := &mockStorjClient{
		deleteBucketFn: func(_ context.Context, _ string) error {
			return uplink.ErrBucketNotEmpty
		},
	}
	srv := NewProvisionerServer(mock, "https://gw.example.com", testLogger())

	_, err := srv.DriverDeleteBucket(context.Background(), &cosi.DriverDeleteBucketRequest{
		BucketId: "full-bucket",
	})
	if err == nil {
		t.Fatal("expected error, got nil")
	}
	if s, ok := status.FromError(err); !ok || s.Code() != codes.FailedPrecondition {
		t.Fatalf("expected FailedPrecondition, got %v", err)
	}
}

func TestDriverGrantBucketAccess_Success(t *testing.T) {
	mock := &mockStorjClient{
		createAccessKeyFn: func(_ context.Context, _ string, _ string, _ uplink.Permission) (string, *edge.Credentials, error) {
			return "api-key-id-123", &edge.Credentials{
				AccessKeyID: "jw3oyqxdlbmqsn4kaq",
				SecretKey:   "jxfzlqb7ce7gdnasoo3qkdkxpaxm",
				Endpoint:    "https://gateway.storjshare.io",
			}, nil
		},
	}
	srv := NewProvisionerServer(mock, "https://gw.example.com", testLogger())

	resp, err := srv.DriverGrantBucketAccess(context.Background(), &cosi.DriverGrantBucketAccessRequest{
		BucketId:           "test-bucket",
		Name:               "access-abc123",
		AuthenticationType: cosi.AuthenticationType_Key,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if resp.AccountId != "api-key-id-123" {
		t.Fatalf("expected account_id %q, got %q", "api-key-id-123", resp.AccountId)
	}

	s3Creds, ok := resp.Credentials[S3Protocol]
	if !ok {
		t.Fatal("expected s3 credentials in response")
	}
	if s3Creds.Secrets[S3AccessKeyID] != "jw3oyqxdlbmqsn4kaq" {
		t.Fatalf("expected accessKeyID %q, got %q", "jw3oyqxdlbmqsn4kaq", s3Creds.Secrets[S3AccessKeyID])
	}
	if s3Creds.Secrets[S3AccessSecretKey] != "jxfzlqb7ce7gdnasoo3qkdkxpaxm" {
		t.Fatalf("expected accessSecretKey in credentials")
	}
	if s3Creds.Secrets[S3Endpoint] != "https://gateway.storjshare.io" {
		t.Fatalf("expected endpoint %q, got %q", "https://gateway.storjshare.io", s3Creds.Secrets[S3Endpoint])
	}
	if s3Creds.Secrets[S3Region] != "us-1" {
		t.Fatalf("expected region %q, got %q", "us-1", s3Creds.Secrets[S3Region])
	}
}

func TestDriverGrantBucketAccess_FallbackEndpoint(t *testing.T) {
	mock := &mockStorjClient{
		createAccessKeyFn: func(_ context.Context, _ string, _ string, _ uplink.Permission) (string, *edge.Credentials, error) {
			return "key-id", &edge.Credentials{
				AccessKeyID: "key1",
				SecretKey:   "secret1",
				Endpoint:    "", // empty endpoint from auth service
			}, nil
		},
	}
	srv := NewProvisionerServer(mock, "https://custom-gw.example.com", testLogger())

	resp, err := srv.DriverGrantBucketAccess(context.Background(), &cosi.DriverGrantBucketAccessRequest{
		BucketId:           "test-bucket",
		Name:               "access-def456",
		AuthenticationType: cosi.AuthenticationType_Key,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if resp.Credentials[S3Protocol].Secrets[S3Endpoint] != "https://custom-gw.example.com" {
		t.Fatalf("expected fallback endpoint, got %q", resp.Credentials[S3Protocol].Secrets[S3Endpoint])
	}
}

func TestDriverGrantBucketAccess_UnsupportedAuthType(t *testing.T) {
	mock := &mockStorjClient{}
	srv := NewProvisionerServer(mock, "https://gw.example.com", testLogger())

	_, err := srv.DriverGrantBucketAccess(context.Background(), &cosi.DriverGrantBucketAccessRequest{
		BucketId:           "test-bucket",
		Name:               "access-xyz",
		AuthenticationType: cosi.AuthenticationType_IAM,
	})
	if err == nil {
		t.Fatal("expected error for unsupported auth type, got nil")
	}
	if s, ok := status.FromError(err); !ok || s.Code() != codes.InvalidArgument {
		t.Fatalf("expected InvalidArgument, got %v", err)
	}
}

func TestDriverGrantBucketAccess_WithExpiry(t *testing.T) {
	var capturedPerm uplink.Permission
	mock := &mockStorjClient{
		createAccessKeyFn: func(_ context.Context, _ string, _ string, perm uplink.Permission) (string, *edge.Credentials, error) {
			capturedPerm = perm
			return "key-id", &edge.Credentials{
				AccessKeyID: "key1",
				SecretKey:   "secret1",
				Endpoint:    "https://gw.example.com",
			}, nil
		},
	}
	srv := NewProvisionerServer(mock, "https://gw.example.com", testLogger())

	before := time.Now()
	_, err := srv.DriverGrantBucketAccess(context.Background(), &cosi.DriverGrantBucketAccessRequest{
		BucketId:           "test-bucket",
		Name:               "access-expiry",
		AuthenticationType: cosi.AuthenticationType_Key,
		Parameters: map[string]string{
			"expiry": "30d",
		},
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	expectedNotAfter := before.Add(30 * 24 * time.Hour)
	if capturedPerm.NotAfter.Before(expectedNotAfter.Add(-time.Minute)) || capturedPerm.NotAfter.After(expectedNotAfter.Add(time.Minute)) {
		t.Fatalf("expected NotAfter around %v, got %v", expectedNotAfter, capturedPerm.NotAfter)
	}
}

func TestDriverGrantBucketAccess_WithExpiryHours(t *testing.T) {
	var capturedPerm uplink.Permission
	mock := &mockStorjClient{
		createAccessKeyFn: func(_ context.Context, _ string, _ string, perm uplink.Permission) (string, *edge.Credentials, error) {
			capturedPerm = perm
			return "key-id", &edge.Credentials{
				AccessKeyID: "key1",
				SecretKey:   "secret1",
			}, nil
		},
	}
	srv := NewProvisionerServer(mock, "https://gw.example.com", testLogger())

	before := time.Now()
	_, err := srv.DriverGrantBucketAccess(context.Background(), &cosi.DriverGrantBucketAccessRequest{
		BucketId:           "test-bucket",
		Name:               "access-expiry-hours",
		AuthenticationType: cosi.AuthenticationType_Key,
		Parameters: map[string]string{
			"expiry": "48h",
		},
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	expectedNotAfter := before.Add(48 * time.Hour)
	if capturedPerm.NotAfter.Before(expectedNotAfter.Add(-time.Minute)) || capturedPerm.NotAfter.After(expectedNotAfter.Add(time.Minute)) {
		t.Fatalf("expected NotAfter around %v, got %v", expectedNotAfter, capturedPerm.NotAfter)
	}
}

func TestDriverGrantBucketAccess_InvalidExpiry(t *testing.T) {
	mock := &mockStorjClient{}
	srv := NewProvisionerServer(mock, "https://gw.example.com", testLogger())

	_, err := srv.DriverGrantBucketAccess(context.Background(), &cosi.DriverGrantBucketAccessRequest{
		BucketId:           "test-bucket",
		Name:               "access-bad-expiry",
		AuthenticationType: cosi.AuthenticationType_Key,
		Parameters: map[string]string{
			"expiry": "invalid",
		},
	})
	if err == nil {
		t.Fatal("expected error for invalid expiry, got nil")
	}
	if s, ok := status.FromError(err); !ok || s.Code() != codes.InvalidArgument {
		t.Fatalf("expected InvalidArgument, got %v", err)
	}
}

func TestDriverGrantBucketAccess_NoExpiry(t *testing.T) {
	var capturedPerm uplink.Permission
	mock := &mockStorjClient{
		createAccessKeyFn: func(_ context.Context, _ string, _ string, perm uplink.Permission) (string, *edge.Credentials, error) {
			capturedPerm = perm
			return "key-id", &edge.Credentials{
				AccessKeyID: "key1",
				SecretKey:   "secret1",
			}, nil
		},
	}
	srv := NewProvisionerServer(mock, "https://gw.example.com", testLogger())

	_, err := srv.DriverGrantBucketAccess(context.Background(), &cosi.DriverGrantBucketAccessRequest{
		BucketId:           "test-bucket",
		Name:               "access-no-expiry",
		AuthenticationType: cosi.AuthenticationType_Key,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !capturedPerm.NotAfter.IsZero() {
		t.Fatalf("expected zero NotAfter when no expiry set, got %v", capturedPerm.NotAfter)
	}
}

func TestDriverGrantBucketAccess_CreateKeyError(t *testing.T) {
	mock := &mockStorjClient{
		createAccessKeyFn: func(_ context.Context, _ string, _ string, _ uplink.Permission) (string, *edge.Credentials, error) {
			return "", nil, fmt.Errorf("satellite unavailable")
		},
	}
	srv := NewProvisionerServer(mock, "https://gw.example.com", testLogger())

	_, err := srv.DriverGrantBucketAccess(context.Background(), &cosi.DriverGrantBucketAccessRequest{
		BucketId:           "test-bucket",
		Name:               "access-fail",
		AuthenticationType: cosi.AuthenticationType_Key,
	})
	if err == nil {
		t.Fatal("expected error, got nil")
	}
	if s, ok := status.FromError(err); !ok || s.Code() != codes.Internal {
		t.Fatalf("expected Internal error, got %v", err)
	}
}

func TestParseDuration(t *testing.T) {
	tests := []struct {
		input   string
		want    time.Duration
		wantErr bool
	}{
		{"30d", 30 * 24 * time.Hour, false},
		{"1d", 24 * time.Hour, false},
		{"24h", 24 * time.Hour, false},
		{"2h30m", 2*time.Hour + 30*time.Minute, false},
		{"0d", 0, true},
		{"-1d", 0, true},
		{"-1h", 0, true},
		{"invalid", 0, true},
		{"", 0, true},
		{"abc d", 0, true},
	}
	for _, tc := range tests {
		t.Run(tc.input, func(t *testing.T) {
			got, err := parseDuration(tc.input)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected error for input %q, got %v", tc.input, got)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error for input %q: %v", tc.input, err)
			}
			if got != tc.want {
				t.Fatalf("expected %v for input %q, got %v", tc.want, tc.input, got)
			}
		})
	}
}

func TestDriverRevokeBucketAccess_Success(t *testing.T) {
	var capturedName string
	mock := &mockStorjClient{
		deleteAccessKeyFn: func(_ context.Context, grantName string) error {
			capturedName = grantName
			return nil
		},
	}
	srv := NewProvisionerServer(mock, "https://gw.example.com", testLogger())

	_, err := srv.DriverRevokeBucketAccess(context.Background(), &cosi.DriverRevokeBucketAccessRequest{
		AccountId: "api-key-id-456",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if capturedName != "api-key-id-456" {
		t.Fatalf("expected DeleteAccessKey called with %q, got %q", "api-key-id-456", capturedName)
	}
}

func TestDriverRevokeBucketAccess_Error(t *testing.T) {
	mock := &mockStorjClient{
		deleteAccessKeyFn: func(_ context.Context, _ string) error {
			return fmt.Errorf("satellite unavailable")
		},
	}
	srv := NewProvisionerServer(mock, "https://gw.example.com", testLogger())

	_, err := srv.DriverRevokeBucketAccess(context.Background(), &cosi.DriverRevokeBucketAccessRequest{
		AccountId: "some-key-id",
	})
	if err == nil {
		t.Fatal("expected error, got nil")
	}
	if s, ok := status.FromError(err); !ok || s.Code() != codes.Internal {
		t.Fatalf("expected Internal error, got %v", err)
	}
}
