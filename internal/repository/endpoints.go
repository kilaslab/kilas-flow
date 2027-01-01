package repository

import (
	"context"
	"crypto/rand"
	"encoding/base32"
	"errors"
	"fmt"
	"strings"
	"time"

	"gorm.io/gorm"
)

// EndpointRepository is what the API endpoint router and the endpoint listing
// need: a tenant's public handle, and the endpoints served under it.
type EndpointRepository interface {
	// EndpointHandle returns the tenant's public handle, minting it on first
	// use. It never changes afterwards, so a URL given out stays valid.
	EndpointHandle(ctx context.Context, tenant TenantScope) (string, error)
	// TenantForEndpointHandle is the router's unscoped lookup: a request names
	// a handle, and the handle names one tenant.
	TenantForEndpointHandle(ctx context.Context, handle string) (string, error)
	// Endpoints lists every API endpoint binding of one tenant, ordered by
	// pattern and method.
	Endpoints(ctx context.Context, tenant TenantScope) ([]WebhookBinding, error)
	// StagingEndpoints lists the ones that answer under the tenant's staging
	// handle, which Endpoints leaves out.
	StagingEndpoints(ctx context.Context, tenant TenantScope) ([]WebhookBinding, error)
	// StagingHandle is the handle they answer under, minted on first use.
	StagingHandle(ctx context.Context, tenant TenantScope) (string, error)
}

var _ EndpointRepository = (*GORMWorkflowStore)(nil)

// endpointHandleLength is a handle's length: ten base32 characters, 50 bits
// drawn from crypto/rand. A handle is not a secret — it is printed in every
// endpoint URL and API document — so it only has to be unique and not reveal
// the tenant id, which a SaaS host may consider internal.
const endpointHandleLength = 10

var handleEncoding = base32.StdEncoding.WithPadding(base32.NoPadding)

// mintEndpointHandle draws one candidate handle: lowercase base32, so it is
// safe in a URL segment and reads unambiguously.
func mintEndpointHandle() (string, error) { return mintHandle(endpointHandleLength) }

func mintHandle(length int) (string, error) {
	// Five bits a character, with a byte to spare.
	raw := make([]byte, length*5/8+1)
	if _, err := rand.Read(raw); err != nil {
		return "", fmt.Errorf("mint endpoint handle: %w", err)
	}
	return strings.ToLower(handleEncoding.EncodeToString(raw))[:length], nil
}

// EndpointHandle returns the tenant's handle, creating it on first use.
//
// Two first requests racing both try to insert; the loser's insert violates
// the primary key and it reads the winner's row, so both answer with the same
// handle. A collision with another tenant's handle (one in 2^50 per draw) is
// the same violation on the other index, and is retried with a fresh draw.
func (store *GORMWorkflowStore) EndpointHandle(ctx context.Context, tenant TenantScope) (string, error) {
	if err := tenant.validate(); err != nil {
		return "", err
	}
	db := store.db.WithContext(ctx)
	for attempt := 0; attempt < 4; attempt++ {
		var existing endpointHandleModel
		err := db.Where("tenant_id = ?", tenant.ID).First(&existing).Error
		if err == nil {
			return existing.Handle, nil
		}
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return "", fmt.Errorf("read endpoint handle: %w: %w", ErrUnavailable, err)
		}
		handle, err := mintEndpointHandle()
		if err != nil {
			return "", err
		}
		err = db.Create(&endpointHandleModel{TenantID: tenant.ID, Handle: handle, CreatedAt: time.Now().UTC()}).Error
		if err == nil {
			return handle, nil
		}
		if !errors.Is(err, gorm.ErrDuplicatedKey) {
			return "", fmt.Errorf("record endpoint handle: %w", err)
		}
	}
	return "", fmt.Errorf("record endpoint handle: no unique handle after several attempts")
}

// TenantForEndpointHandle resolves a handle to its tenant.
//
// Like Resolve it is deliberately unscoped: the request carries no session,
// and the handle is the only thing it names. The handle is unique, so it names
// at most one tenant, and everything the router does after this is scoped by
// the tenant it returns. A staging handle (IsStagingHandle) names its tenant too.
func (store *GORMWorkflowStore) TenantForEndpointHandle(ctx context.Context, handle string) (string, error) {
	if !storableRoute(handle) {
		return "", mapNotFound(gorm.ErrRecordNotFound, "endpoint handle")
	}
	handle = strings.ToLower(strings.TrimSpace(handle))
	if handle == "" {
		return "", mapNotFound(gorm.ErrRecordNotFound, "endpoint handle")
	}
	column := "handle"
	if IsStagingHandle(handle) {
		column = "staging_handle"
	}
	var model endpointHandleModel
	if err := store.db.WithContext(ctx).Where(column+" = ?", handle).First(&model).Error; err != nil {
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return "", fmt.Errorf("resolve endpoint handle: %w: %w", ErrUnavailable, err)
		}
		return "", mapNotFound(err, "endpoint handle")
	}
	return model.TenantID, nil
}

// ErrEndpointHostTaken is a host another workspace is served at.
var ErrEndpointHostTaken = errors.New("another workspace is served at this host")

// EndpointHost is the host one workspace's API is served at.
type EndpointHost struct {
	Host     string
	TenantID string
	// ProvenAt is when the workspace's DNS record for the host was found. Nil
	// is a host nobody proved.
	ProvenAt  *time.Time
	CreatedAt time.Time
}

// EndpointHostClaim is a workspace that takes a host.
type EndpointHostClaim struct {
	Host string
	// Proven is whether its DNS record was found.
	Proven bool
	// From is the workspace the host is taken from, when the caller found that
	// it may be: one that never proved it, or whose proof is gone.
	From string
}

// EndpointHostRepository keeps the host each workspace's API is served at.
type EndpointHostRepository interface {
	// EndpointHosts is every workspace's host, by host. It is the router's
	// unscoped read, as TenantForEndpointHandle is: a request names a host, and
	// the host names one workspace.
	EndpointHosts(ctx context.Context) ([]EndpointHost, error)
	// SetEndpointHost serves the workspace at a host instead of the one it had.
	// A host another workspace holds is ErrEndpointHostTaken, and nothing
	// changes, unless the claim names that workspace. The host is stored as
	// given: the caller lower-cases and checks it.
	SetEndpointHost(ctx context.Context, tenant TenantScope, claim EndpointHostClaim) error
	// ClearEndpointHost leaves the workspace with no host of its own. A
	// workspace with none is not an error.
	ClearEndpointHost(ctx context.Context, tenant TenantScope) error
	// RemoveEndpointHost takes a host from whichever workspace has it, for the
	// operator. It is ErrNotFound when none does.
	RemoveEndpointHost(ctx context.Context, host string) error
}

var _ EndpointHostRepository = (*GORMWorkflowStore)(nil)

// EndpointHosts reads every workspace's host.
func (store *GORMWorkflowStore) EndpointHosts(ctx context.Context) ([]EndpointHost, error) {
	var models []endpointHostModel
	if err := store.db.WithContext(ctx).Order("host").Find(&models).Error; err != nil {
		return nil, fmt.Errorf("list endpoint hosts: %w: %w", ErrUnavailable, err)
	}
	hosts := make([]EndpointHost, 0, len(models))
	for _, model := range models {
		hosts = append(hosts, EndpointHost(model))
	}
	return hosts, nil
}

// SetEndpointHost replaces the tenant's host in one transaction: the old row
// goes and the new one is written, so a host another tenant holds fails the
// insert and rolls the delete back with it.
func (store *GORMWorkflowStore) SetEndpointHost(ctx context.Context, tenant TenantScope, claim EndpointHostClaim) error {
	if err := tenant.validate(); err != nil {
		return err
	}
	now := time.Now().UTC()
	row := endpointHostModel{Host: claim.Host, TenantID: tenant.ID, CreatedAt: now}
	if claim.Proven {
		row.ProvenAt = &now
	}
	for {
		err := store.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
			// One statement for both rows: two workspaces that take each other's
			// host at once would wait for one another over two.
			if err := tx.Where("tenant_id = ? OR (tenant_id = ? AND host = ?)", tenant.ID, claim.From, claim.Host).
				Delete(&endpointHostModel{}).Error; err != nil {
				return err
			}
			return tx.Create(&row).Error
		})
		if err == nil {
			return nil
		}
		if !errors.Is(err, gorm.ErrDuplicatedKey) {
			return fmt.Errorf("record endpoint host: %w", err)
		}
		// The row in the way is another workspace's, or one this workspace wrote
		// in a request of the same moment. Another try deletes that one.
		var others int64
		if err := store.db.WithContext(ctx).Model(&endpointHostModel{}).
			Where("host = ? AND tenant_id NOT IN ?", claim.Host, []string{tenant.ID, claim.From}).Count(&others).Error; err != nil {
			return fmt.Errorf("read who has the endpoint host: %w", err)
		}
		if others > 0 {
			return ErrEndpointHostTaken
		}
		if err := ctx.Err(); err != nil {
			return fmt.Errorf("record endpoint host: %w", err)
		}
	}
}

// RemoveEndpointHost deletes a host, whoever has it.
func (store *GORMWorkflowStore) RemoveEndpointHost(ctx context.Context, host string) error {
	removed := store.db.WithContext(ctx).Where("host = ?", host).Delete(&endpointHostModel{})
	if removed.Error != nil {
		return fmt.Errorf("remove endpoint host: %w", removed.Error)
	}
	if removed.RowsAffected == 0 {
		return ErrNotFound
	}
	return nil
}

// ClearEndpointHost deletes the tenant's host.
func (store *GORMWorkflowStore) ClearEndpointHost(ctx context.Context, tenant TenantScope) error {
	if err := tenant.validate(); err != nil {
		return err
	}
	if err := store.db.WithContext(ctx).Where("tenant_id = ?", tenant.ID).Delete(&endpointHostModel{}).Error; err != nil {
		return fmt.Errorf("clear endpoint host: %w", err)
	}
	return nil
}

// Endpoints lists one tenant's API endpoint bindings.
//
// Bindings exist only for active workflows, so this is exactly the set of
// endpoints that answer right now.
func (store *GORMWorkflowStore) Endpoints(ctx context.Context, tenant TenantScope) ([]WebhookBinding, error) {
	return store.endpoints(ctx, tenant, false)
}

// StagingEndpoints lists the endpoints that answer on the tenant's staging side.
func (store *GORMWorkflowStore) StagingEndpoints(ctx context.Context, tenant TenantScope) ([]WebhookBinding, error) {
	return store.endpoints(ctx, tenant, true)
}

func (store *GORMWorkflowStore) endpoints(ctx context.Context, tenant TenantScope, staging bool) ([]WebhookBinding, error) {
	if err := tenant.validate(); err != nil {
		return nil, err
	}
	var models []webhookBindingModel
	if err := store.db.WithContext(ctx).
		Where("tenant_id = ? AND api_key <> '' AND staging = ?", tenant.ID, staging).
		Order("api_pattern ASC, method ASC").Find(&models).Error; err != nil {
		return nil, fmt.Errorf("list endpoints: %w: %w", ErrUnavailable, err)
	}
	bindings := make([]WebhookBinding, 0, len(models))
	for _, model := range models {
		binding, err := bindingFromModel(model)
		if err != nil {
			// One row that no longer decodes must not take every endpoint of
			// the workspace down with it: it is left out, so it answers 404,
			// and reactivating its workflow rewrites it.
			continue
		}
		bindings = append(bindings, binding)
	}
	return bindings, nil
}
