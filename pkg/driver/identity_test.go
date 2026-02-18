// Copyright (C) 2026 Storj Labs, Inc.
// See LICENSE for copying information.

package driver

import (
	"context"
	"testing"

	cosi "sigs.k8s.io/container-object-storage-interface-spec"
)

func TestDriverGetInfo(t *testing.T) {
	s := &IdentityServer{}
	resp, err := s.DriverGetInfo(context.Background(), &cosi.DriverGetInfoRequest{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if resp.Name != DriverName {
		t.Fatalf("expected driver name %q, got %q", DriverName, resp.Name)
	}
}
