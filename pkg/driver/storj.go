// Copyright (C) 2026 Storj Labs, Inc.
// See LICENSE for copying information.

package driver

import (
	"context"

	"storj.io/uplink"
	"storj.io/uplink/edge"
)

// StorjClient abstracts Storj uplink operations for testability.
type StorjClient interface {
	EnsureBucket(ctx context.Context, name string) error
	DeleteBucket(ctx context.Context, name string) error
	StatBucket(ctx context.Context, name string) error
	ShareAccess(bucket string, perm uplink.Permission) (*uplink.Access, error)
	RegisterAccess(ctx context.Context, access *uplink.Access) (*edge.Credentials, error)
}

// RealStorjClient implements StorjClient using the actual uplink library.
type RealStorjClient struct {
	access     *uplink.Access
	edgeConfig edge.Config
}

// NewRealStorjClient creates a new RealStorjClient from a serialized access grant.
func NewRealStorjClient(accessGrant string, authServiceAddress string) (*RealStorjClient, error) {
	access, err := uplink.ParseAccess(accessGrant)
	if err != nil {
		return nil, err
	}
	return &RealStorjClient{
		access: access,
		edgeConfig: edge.Config{
			AuthServiceAddress: authServiceAddress,
		},
	}, nil
}

// EnsureBucket creates a bucket if it doesn't exist.
func (c *RealStorjClient) EnsureBucket(ctx context.Context, name string) error {
	project, err := uplink.OpenProject(ctx, c.access)
	if err != nil {
		return err
	}
	defer func() { _ = project.Close() }()

	_, err = project.EnsureBucket(ctx, name)
	return err
}

// DeleteBucket deletes a bucket. Returns uplink errors (ErrBucketNotFound, ErrBucketNotEmpty).
func (c *RealStorjClient) DeleteBucket(ctx context.Context, name string) error {
	project, err := uplink.OpenProject(ctx, c.access)
	if err != nil {
		return err
	}
	defer func() { _ = project.Close() }()

	_, err = project.DeleteBucket(ctx, name)
	return err
}

// StatBucket returns an error if the bucket does not exist.
func (c *RealStorjClient) StatBucket(ctx context.Context, name string) error {
	project, err := uplink.OpenProject(ctx, c.access)
	if err != nil {
		return err
	}
	defer func() { _ = project.Close() }()

	_, err = project.StatBucket(ctx, name)
	return err
}

// ShareAccess creates a restricted access grant scoped to the given bucket.
func (c *RealStorjClient) ShareAccess(bucket string, perm uplink.Permission) (*uplink.Access, error) {
	return c.access.Share(perm, uplink.SharePrefix{Bucket: bucket})
}

// RegisterAccess registers a restricted access with the auth service to get S3 credentials.
func (c *RealStorjClient) RegisterAccess(ctx context.Context, access *uplink.Access) (*edge.Credentials, error) {
	return c.edgeConfig.RegisterAccess(ctx, access, &edge.RegisterAccessOptions{})
}
