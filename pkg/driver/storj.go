// Copyright (C) 2026 Storj Labs, Inc.
// See LICENSE for copying information.

package driver

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"time"

	"storj.io/uplink"
	"storj.io/uplink/edge"
)

// StorjClient abstracts Storj operations for testability.
type StorjClient interface {
	// CreateAccessKey creates a new API key via the satellite REST API,
	// restricts it to the given bucket, registers it with the auth service,
	// and returns S3 credentials along with the grant name (for later deletion).
	CreateAccessKey(ctx context.Context, name string, bucket string, perm uplink.Permission) (grantName string, creds *edge.Credentials, err error)

	// DeleteAccessKey deletes an API key by its ID via the satellite REST API.
	DeleteAccessKey(ctx context.Context, grantName string) error

	// EnsureBucket creates a bucket if it doesn't exist, using a temporary access key.
	EnsureBucket(ctx context.Context, name string) error

	// DeleteBucket deletes a bucket, using a temporary access key.
	DeleteBucket(ctx context.Context, name string) error
}

// StorjRESTClient implements StorjClient using the satellite REST API and uplink library.
type StorjRESTClient struct {
	satelliteURL     string
	satelliteAddress string
	restKey          string
	projectID        string
	edgeConfig       edge.Config
	httpClient       *http.Client
}

// NewRealStorjClient creates a new StorjRESTClient.
func NewRealStorjClient(satelliteURL, satelliteAddress, restKey, projectID, authServiceAddress string) *StorjRESTClient {
	return &StorjRESTClient{
		satelliteURL:     satelliteURL,
		satelliteAddress: satelliteAddress,
		restKey:          restKey,
		projectID:        projectID,
		edgeConfig: edge.Config{
			AuthServiceAddress: authServiceAddress,
		},
		httpClient: &http.Client{},
	}
}

// doRequest performs an authenticated HTTP request to the satellite console API.
func (c *StorjRESTClient) doRequest(ctx context.Context, method, path string, body io.Reader) (*http.Response, error) {
	url := c.satelliteURL + path
	req, err := http.NewRequestWithContext(ctx, method, url, body)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+c.restKey)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	return c.httpClient.Do(req)
}

// apiKeyCreateResponse is the response from POST /public/v1/apikeys/create.
type apiKeyCreateResponse struct {
	Key     string `json:"key"`
	KeyInfo struct {
		ID string `json:"id"`
	} `json:"keyInfo"`
}

// createAPIKey creates a new macaroon API key via the satellite REST API.
func (c *StorjRESTClient) createAPIKey(ctx context.Context, name string) (*apiKeyCreateResponse, error) {
	reqBody, err := json.Marshal(map[string]string{
		"projectID": c.projectID,
		"name":      name,
	})
	if err != nil {
		return nil, fmt.Errorf("marshaling request: %w", err)
	}

	resp, err := c.doRequest(ctx, "POST", "/public/v1/apikeys/create", bytes.NewReader(reqBody))
	if err != nil {
		return nil, fmt.Errorf("creating API key: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		return nil, fmt.Errorf("creating API key: status %d: %s", resp.StatusCode, string(body))
	}

	var result apiKeyCreateResponse
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return nil, fmt.Errorf("decoding API key response: %w", err)
	}
	return &result, nil
}

// deleteAPIKey deletes an API key by ID via the satellite REST API.
func (c *StorjRESTClient) deleteAPIKey(ctx context.Context, apiKeyID string) error {
	resp, err := c.doRequest(ctx, "DELETE", "/public/v1/apikeys/delete/"+apiKeyID, nil)
	if err != nil {
		return fmt.Errorf("deleting API key: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("deleting API key: status %d: %s", resp.StatusCode, string(body))
	}
	return nil
}

// CreateAccessKey creates a new API key, restricts it to a bucket, and registers
// with the auth service to get S3 credentials.
func (c *StorjRESTClient) CreateAccessKey(ctx context.Context, name string, bucket string, perm uplink.Permission) (string, *edge.Credentials, error) {
	result, err := c.createAPIKey(ctx, name)
	if err != nil {
		return "", nil, err
	}

	access, err := uplink.RequestAccessWithPassphrase(ctx, c.satelliteAddress, result.Key, "")
	if err != nil {
		// Clean up the API key on failure.
		_ = c.deleteAPIKey(ctx, result.KeyInfo.ID)
		return "", nil, fmt.Errorf("deriving access grant: %w", err)
	}

	restricted, err := access.Share(perm, uplink.SharePrefix{Bucket: bucket})
	if err != nil {
		_ = c.deleteAPIKey(ctx, result.KeyInfo.ID)
		return "", nil, fmt.Errorf("restricting access: %w", err)
	}

	creds, err := c.edgeConfig.RegisterAccess(ctx, restricted, &edge.RegisterAccessOptions{})
	if err != nil {
		_ = c.deleteAPIKey(ctx, result.KeyInfo.ID)
		return "", nil, fmt.Errorf("registering access: %w", err)
	}

	return result.KeyInfo.ID, creds, nil
}

// DeleteAccessKey deletes an API key by its ID.
func (c *StorjRESTClient) DeleteAccessKey(ctx context.Context, apiKeyID string) error {
	return c.deleteAPIKey(ctx, apiKeyID)
}

// withTempAccess creates a temporary API key, opens a project, runs fn, then deletes the key.
func (c *StorjRESTClient) withTempAccess(ctx context.Context, fn func(project *uplink.Project) error) error {
	tempName := "cosi-temp-" + strconv.FormatInt(time.Now().UnixNano(), 36)
	result, err := c.createAPIKey(ctx, tempName)
	if err != nil {
		return err
	}
	defer func() { _ = c.deleteAPIKey(ctx, result.KeyInfo.ID) }()

	access, err := uplink.RequestAccessWithPassphrase(ctx, c.satelliteAddress, result.Key, "")
	if err != nil {
		return fmt.Errorf("deriving access grant: %w", err)
	}

	project, err := uplink.OpenProject(ctx, access)
	if err != nil {
		return fmt.Errorf("opening project: %w", err)
	}
	defer func() { _ = project.Close() }()

	return fn(project)
}

// EnsureBucket creates a bucket if it doesn't exist.
func (c *StorjRESTClient) EnsureBucket(ctx context.Context, name string) error {
	return c.withTempAccess(ctx, func(project *uplink.Project) error {
		_, err := project.EnsureBucket(ctx, name)
		return err
	})
}

// DeleteBucket deletes a bucket.
func (c *StorjRESTClient) DeleteBucket(ctx context.Context, name string) error {
	return c.withTempAccess(ctx, func(project *uplink.Project) error {
		_, err := project.DeleteBucket(ctx, name)
		return err
	})
}
