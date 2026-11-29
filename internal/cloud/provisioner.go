package cloud

import (
	"context"
	"errors"
)

// ErrProvisionerNotConfigured signals that Pro cloud-machine provisioning is not enabled on this node yet.
var ErrProvisionerNotConfigured = errors.New("pro cloud execution provisioner is not enabled on this server")

// ProvisionRequest carries parameters for Phase 2 Pro managed execution hosts.
type ProvisionRequest struct {
	OwnerID string `json:"owner_id"`
	Name    string `json:"name"`
	Region  string `json:"region,omitempty"`
}

// Provisioner is the Phase 2 seam for Modex Cloud Pro managed execution machines.
// Provisioned machines register into the same HostRecord registry with kind=cloud_pro
// and connect over the exact same Edge POP data plane.
type Provisioner interface {
	Provision(ctx context.Context, req ProvisionRequest) (HostRecord, error)
	Start(ctx context.Context, hostID string) error
	Stop(ctx context.Context, hostID string) error
	Destroy(ctx context.Context, hostID string) error
}

type NoopProvisioner struct{}

func (NoopProvisioner) Provision(context.Context, ProvisionRequest) (HostRecord, error) {
	return HostRecord{}, ErrProvisionerNotConfigured
}
func (NoopProvisioner) Start(context.Context, string) error   { return ErrProvisionerNotConfigured }
func (NoopProvisioner) Stop(context.Context, string) error    { return ErrProvisionerNotConfigured }
func (NoopProvisioner) Destroy(context.Context, string) error { return ErrProvisionerNotConfigured }
