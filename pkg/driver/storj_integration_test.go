// Copyright (C) 2026 Storj Labs, Inc.
// See LICENSE for copying information.

package driver

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"io"
	"net/url"
	"os"
	"strings"
	"testing"

	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"

	"storj.io/uplink"
)

func TestRestClient(t *testing.T) {
	restKey := os.Getenv("STORJ_TEST_REST_KEY")
	projectID := os.Getenv("STORJ_TEST_PROJECT_ID")
	satelliteAddress := os.Getenv("STORJ_TEST_SATELLITE_ADDRESS")

	if restKey == "" || projectID == "" || satelliteAddress == "" {
		t.Skip("skipping integration test: set STORJ_TEST_REST_KEY, STORJ_TEST_PROJECT_ID, STORJ_TEST_SATELLITE_ADDRESS")
	}

	// Derive satellite URL from the address (e.g. "nodeID@satellite.qa.storj.io:7777" -> "https://satellite.qa.storj.io")
	satelliteURL := os.Getenv("STORJ_TEST_SATELLITE_URL")
	if satelliteURL == "" {
		host := satelliteAddress
		if idx := strings.Index(host, "@"); idx >= 0 {
			host = host[idx+1:]
		}
		if idx := strings.LastIndex(host, ":"); idx >= 0 {
			host = host[:idx]
		}
		satelliteURL = "https://" + host
	}
	authService := os.Getenv("STORJ_TEST_AUTH_SERVICE")
	if authService == "" {
		authService = "auth.storjshare.io:7777"
	}

	ctx := context.Background()
	client := NewRealStorjClient(satelliteURL, satelliteAddress, restKey, projectID, authService)

	// Generate a random bucket name.
	randBytes := make([]byte, 8)
	_, err := rand.Read(randBytes)
	if err != nil {
		t.Fatalf("generating random bytes: %v", err)
	}
	bucketName := "cosi-test-" + hex.EncodeToString(randBytes)

	// 1. Create bucket.
	t.Logf("creating bucket %q", bucketName)
	err = client.EnsureBucket(ctx, bucketName)
	if err != nil {
		t.Fatalf("EnsureBucket: %v", err)
	}

	// 2. Create access key restricted to the bucket.
	t.Logf("creating access key for bucket %q", bucketName)
	grantName, creds, err := client.CreateAccessKey(ctx, "cosi-test-access-"+hex.EncodeToString(randBytes), bucketName, uplink.FullPermission())
	if err != nil {
		_ = client.DeleteBucket(ctx, bucketName)
		t.Fatalf("CreateAccessKey: %v", err)
	}
	t.Logf("got S3 credentials: accessKeyID=%s endpoint=%s", creds.AccessKeyID, creds.Endpoint)

	if creds.AccessKeyID == "" {
		t.Fatal("expected non-empty AccessKeyID")
	}
	if creds.SecretKey == "" {
		t.Fatal("expected non-empty SecretKey")
	}

	// 3. Create S3 client using the generated credentials.
	endpoint := creds.Endpoint
	if endpoint == "" {
		endpoint = os.Getenv("STORJ_TEST_S3_ENDPOINT")
		if endpoint == "" {
			endpoint = "https://gateway.storjshare.io"
		}
	}

	parsedURL, err := url.Parse(endpoint)
	if err != nil {
		_ = client.DeleteAccessKey(ctx, grantName)
		_ = client.DeleteBucket(ctx, bucketName)
		t.Fatalf("parsing S3 endpoint: %v", err)
	}

	s3Client, err := minio.New(parsedURL.Host, &minio.Options{
		Creds:  credentials.NewStaticV4(creds.AccessKeyID, creds.SecretKey, ""),
		Secure: parsedURL.Scheme == "https",
	})
	if err != nil {
		_ = client.DeleteAccessKey(ctx, grantName)
		_ = client.DeleteBucket(ctx, bucketName)
		t.Fatalf("creating S3 client: %v", err)
	}

	// 4. Upload a small object via S3.
	testData := []byte("hello from cosi integration test")
	t.Logf("uploading test object to bucket %q via S3", bucketName)
	_, err = s3Client.PutObject(ctx, bucketName, "test-object.txt", bytes.NewReader(testData), int64(len(testData)), minio.PutObjectOptions{
		ContentType: "text/plain",
	})
	fmt.Println("Object is uploaded")
	if err != nil {
		_ = client.DeleteAccessKey(ctx, grantName)
		_ = client.DeleteBucket(ctx, bucketName)
		t.Fatalf("S3 PutObject: %v", err)
	}

	// 5. Download and verify the object via S3.
	t.Log("downloading test object via S3")
	obj, err := s3Client.GetObject(ctx, bucketName, "test-object.txt", minio.GetObjectOptions{})
	if err != nil {
		_ = client.DeleteAccessKey(ctx, grantName)
		_ = client.DeleteBucket(ctx, bucketName)
		t.Fatalf("S3 GetObject: %v", err)
	}
	downloaded, err := io.ReadAll(obj)
	_ = obj.Close()
	if err != nil {
		_ = client.DeleteAccessKey(ctx, grantName)
		_ = client.DeleteBucket(ctx, bucketName)
		t.Fatalf("reading S3 object: %v", err)
	}
	if string(downloaded) != string(testData) {
		t.Errorf("expected %q, got %q", string(testData), string(downloaded))
	}

	// 6. Delete the object via S3.
	t.Log("deleting test object via S3")
	err = s3Client.RemoveObject(ctx, bucketName, "test-object.txt", minio.RemoveObjectOptions{})
	if err != nil {
		_ = client.DeleteAccessKey(ctx, grantName)
		_ = client.DeleteBucket(ctx, bucketName)
		t.Fatalf("S3 RemoveObject: %v", err)
	}

	// 7. Delete the access key.
	t.Logf("deleting access key %q", grantName)
	err = client.DeleteAccessKey(ctx, grantName)
	if err != nil {
		_ = client.DeleteBucket(ctx, bucketName)
		t.Fatalf("DeleteAccessKey: %v", err)
	}

	// 8. Delete the bucket.
	t.Logf("deleting bucket %q", bucketName)
	err = client.DeleteBucket(ctx, bucketName)
	if err != nil {
		t.Fatalf("DeleteBucket: %v", err)
	}

	t.Log("integration test passed: full lifecycle complete")
}
