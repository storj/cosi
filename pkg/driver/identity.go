// Copyright (C) 2026 Storj Labs, Inc.
// See LICENSE for copying information.

package driver

import (
	"context"

	cosi "sigs.k8s.io/container-object-storage-interface-spec"
)

// DriverName is the unique COSI driver identifier in domain notation.
const DriverName = "cosi.storj.io"

// IdentityServer implements cosi.IdentityServer.
type IdentityServer struct {
	cosi.UnimplementedIdentityServer
}

// DriverGetInfo returns the driver name.
func (s *IdentityServer) DriverGetInfo(_ context.Context, _ *cosi.DriverGetInfoRequest) (*cosi.DriverGetInfoResponse, error) {
	return &cosi.DriverGetInfoResponse{
		Name: DriverName,
	}, nil
}
