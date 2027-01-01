package repository

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"gorm.io/gorm"
	"gorm.io/gorm/schema"

	"github.com/kilaslab/kilas-flow/internal/apiroute"
	"github.com/kilaslab/kilas-flow/internal/auth"
	"github.com/kilaslab/kilas-flow/internal/fielderr"
	"github.com/kilaslab/kilas-flow/internal/ratelimit"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// EndpointKey is a key a tenant hands the callers of its own API: what an API
// Endpoint node set to apiKey authentication checks.
//
// It is a different thing from a management API key. It is minted with its own
// version prefix (kfk1_), stored in its own table, and the management API never
// looks it up, so a key leaked from a tenant's customer can call the endpoints
// it was scoped to and nothing else.
type EndpointKey struct {
	ID   string
	Name string
	// Prefix is the public part of the key, shown so a person can tell two keys
	// apart. It is not a secret.
	Prefix string
	// Endpoints are the endpoints the key may call, as "METHOD /v1/path". Empty
	// means every endpoint of the tenant that uses key authentication.
	Endpoints []string
	// RateLimitPerMinute is the key's own allowance across every endpoint it
	// calls. Zero is no limit of its own (the tenant's webhook allowance and an
	// endpoint's own limit still apply).
	RateLimitPerMinute int
	// Staging says which side the key opens: the staging endpoints, or the
	// production ones. No key opens both.
	Staging   bool
	CreatedAt time.Time
}

// EndpointKeySpec is what a person chooses when creating a key.
type EndpointKeySpec struct {
	Name               string
	Endpoints          []string
	RateLimitPerMinute int
	Staging            bool
}

// Bounds on one key and on a tenant's set.
const (
	EndpointKeyNameMaxLength = 64
	// EndpointKeysPerTenantMax bounds a tenant's keys. Each key with its own
	// limit is one rate limit bucket, and that table is meant to stay small.
	EndpointKeysPerTenantMax = 100
	// EndpointKeyEndpointsMax bounds the endpoints one key is scoped to.
	EndpointKeyEndpointsMax = 100
	// EndpointKeyRateLimitMax is the highest per-minute allowance a key takes.
	EndpointKeyRateLimitMax = 100_000
)

// ErrEndpointKeyInvalid reports a spec the store refuses.
var ErrEndpointKeyInvalid = errors.New("endpoint key is invalid")

// ErrEndpointKeyRefused reports a presented key that is not one of the
// tenant's: malformed, unknown, another tenant's, or with the wrong secret. The
// four are one error so the answer a caller gets says nothing about which.
var ErrEndpointKeyRefused = errors.New("endpoint key refused")

// EndpointKeyRepository is the persistence boundary for endpoint keys.
type EndpointKeyRepository interface {
	ListEndpointKeys(ctx context.Context, tenant TenantScope) ([]EndpointKey, error)
	// CreateEndpointKey stores a new key and returns it with the whole token,
	// the only time the token exists outside the caller's hands.
	CreateEndpointKey(ctx context.Context, tenant TenantScope, spec EndpointKeySpec) (EndpointKey, string, error)
	DeleteEndpointKey(ctx context.Context, tenant TenantScope, id string) error
	// VerifyEndpointKey checks a presented token against the tenant's keys.
	VerifyEndpointKey(ctx context.Context, tenant TenantScope, token string) (EndpointKey, error)
}

// GORMEndpointKeyStore stores endpoint keys in the endpoint_keys table (000045).
type GORMEndpointKeyStore struct {
	db *gorm.DB
}

var _ EndpointKeyRepository = (*GORMEndpointKeyStore)(nil)

// NewEndpointKeyStore constructs the endpoint key store.
func NewEndpointKeyStore(db *gorm.DB) *GORMEndpointKeyStore {
	return &GORMEndpointKeyStore{db: db}
}

type endpointKeyModel struct {
	ID                 string    `gorm:"primaryKey;size:64"`
	TenantID           string    `gorm:"not null;size:64;index:idx_endpoint_keys_tenant"`
	Name               string    `gorm:"not null;size:64"`
	Prefix             string    `gorm:"not null;size:32;uniqueIndex:uidx_endpoint_keys_prefix"`
	Hash               string    `gorm:"not null;size:64"`
	Endpoints          string    `gorm:"not null;default:'[]'"`
	RateLimitPerMinute int       `gorm:"column:rate_limit_per_minute;not null;default:0"`
	Staging            bool      `gorm:"not null;default:false"`
	CreatedAt          time.Time `gorm:"not null"`
}

func (endpointKeyModel) TableName(namer schema.Namer) string {
	return namer.TableName("endpoint_keys")
}

func endpointKeyFromModel(model endpointKeyModel) EndpointKey {
	endpoints := []string{}
	// A row this store wrote always decodes; one that does not is read as no
	// endpoints at all rather than as "every endpoint", which is what an empty
	// list means. Failing closed is the safe reading of a corrupt scope.
	if err := json.Unmarshal([]byte(model.Endpoints), &endpoints); err != nil {
		endpoints = []string{invalidEndpointScope}
	}
	return EndpointKey{
		ID: model.ID, Name: model.Name, Prefix: model.Prefix, Endpoints: endpoints,
		RateLimitPerMinute: model.RateLimitPerMinute, Staging: model.Staging, CreatedAt: model.CreatedAt,
	}
}

// invalidEndpointScope stands in for a scope that could not be read. It parses
// as no endpoint, so a key carrying it is allowed nowhere.
const invalidEndpointScope = "!unreadable"

// endpointKeyMethods are the methods a scope entry may name: the ones an API
// Endpoint node can answer.
var endpointKeyMethods = map[string]bool{
	http.MethodGet: true, http.MethodPost: true, http.MethodPut: true, http.MethodPatch: true, http.MethodDelete: true,
}

// NormalizeEndpointScope reads one scope entry, "GET /v1/users/:id", into its
// canonical form. The method is upper-cased and the path re-printed by the
// same parser the router uses, so "get /v1/users/:id/" and the canonical form
// are one entry.
func NormalizeEndpointScope(entry string) (string, error) {
	method, path, found := strings.Cut(strings.TrimSpace(entry), " ")
	method = strings.ToUpper(strings.TrimSpace(method))
	if !found || !endpointKeyMethods[method] {
		return "", fmt.Errorf("%q is not an endpoint; write it as a method and a path, such as GET /v1/users/:id", entry)
	}
	pattern, err := apiroute.Parse("", strings.TrimSpace(path))
	if err != nil {
		return "", fmt.Errorf("%q: %w", entry, err)
	}
	return method + " " + pattern.Display, nil
}

// Allows reports whether the key may call one endpoint, named by its method and
// its route key (the pattern with parameter names erased, as the binding
// carries it). Parameter names do not matter: a key scoped to
// GET /v1/users/:id still calls the endpoint after it is renamed to :userId.
func (key EndpointKey) Allows(method, routeKey string) bool {
	if len(key.Endpoints) == 0 {
		return true
	}
	for _, entry := range key.Endpoints {
		entryMethod, path, found := strings.Cut(entry, " ")
		if !found || entryMethod != method {
			continue
		}
		pattern, err := apiroute.Parse("", path)
		if err != nil {
			continue
		}
		if pattern.Key == routeKey {
			return true
		}
	}
	return false
}

// ValidateEndpointKeySpec checks a spec the way the store will and returns it
// normalised, so the API can answer a field-level 422 before writing.
func ValidateEndpointKeySpec(spec EndpointKeySpec) (EndpointKeySpec, error) {
	spec.Name = strings.TrimSpace(spec.Name)
	switch {
	case spec.Name == "":
		return spec, invalidEndpointKey("name", "Name is required.")
	case !utf8.ValidString(spec.Name):
		return spec, invalidEndpointKey("name", "Name is not valid UTF-8 text.")
	case utf8.RuneCountInString(spec.Name) > EndpointKeyNameMaxLength:
		return spec, invalidEndpointKey("name", "Name is longer than %d characters.", EndpointKeyNameMaxLength)
	case spec.RateLimitPerMinute < 0:
		return spec, invalidEndpointKey("rateLimitPerMinute", "Rate limit cannot be negative; use 0 for none.")
	case spec.RateLimitPerMinute > EndpointKeyRateLimitMax:
		return spec, invalidEndpointKey("rateLimitPerMinute", "Rate limit is above %d requests a minute.", EndpointKeyRateLimitMax)
	case len(spec.Endpoints) > EndpointKeyEndpointsMax:
		return spec, invalidEndpointKey("endpoints", "Endpoints lists more than %d entries.", EndpointKeyEndpointsMax)
	}
	normalized := make([]string, 0, len(spec.Endpoints))
	seen := map[string]bool{}
	for _, entry := range spec.Endpoints {
		canonical, err := NormalizeEndpointScope(entry)
		if err != nil {
			return spec, invalidEndpointKey("endpoints", "Endpoints: %s", err.Error())
		}
		// One route is one entry however its parameters are named:
		// GET /v1/users/:id and GET /v1/users/:userId are the same endpoint.
		method, path, _ := strings.Cut(canonical, " ")
		pattern, _ := apiroute.Parse("", path)
		if shape := method + " " + pattern.Key; !seen[shape] {
			seen[shape] = true
			normalized = append(normalized, canonical)
		}
	}
	spec.Endpoints = normalized
	return spec, nil
}

func invalidEndpointKey(field, format string, args ...any) error {
	return fmt.Errorf("%w: %w", ErrEndpointKeyInvalid, fielderr.New(field, format, args...))
}

// ListEndpointKeys returns the tenant's keys, newest first. Unpaged:
// EndpointKeysPerTenantMax bounds the set.
func (store *GORMEndpointKeyStore) ListEndpointKeys(ctx context.Context, tenant TenantScope) ([]EndpointKey, error) {
	if err := tenant.validate(); err != nil {
		return nil, err
	}
	var models []endpointKeyModel
	if err := store.db.WithContext(ctx).Where("tenant_id = ?", tenant.ID).Order("created_at DESC, id DESC").Find(&models).Error; err != nil {
		return nil, fmt.Errorf("list endpoint keys: %w", err)
	}
	keys := make([]EndpointKey, 0, len(models))
	for _, model := range models {
		keys = append(keys, endpointKeyFromModel(model))
	}
	return keys, nil
}

// CreateEndpointKey mints and stores a key.
func (store *GORMEndpointKeyStore) CreateEndpointKey(ctx context.Context, tenant TenantScope, spec EndpointKeySpec) (EndpointKey, string, error) {
	if err := tenant.validate(); err != nil {
		return EndpointKey{}, "", err
	}
	spec, err := ValidateEndpointKeySpec(spec)
	if err != nil {
		return EndpointKey{}, "", err
	}
	id, err := workflow.NewID("epk")
	if err != nil {
		return EndpointKey{}, "", err
	}
	endpoints, err := json.Marshal(spec.Endpoints)
	if err != nil {
		return EndpointKey{}, "", fmt.Errorf("encode endpoint key scope: %w", err)
	}
	var minted auth.MintedKey
	var model endpointKeyModel
	err = store.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// Two creates counting at once would each see a free place and both
		// insert, so the count and the insert are serialised per tenant.
		if _, err := lockTenantQuota(tx, quotaLockEndpointKeys, tenant.ID, true); err != nil {
			return err
		}
		var count int64
		if err := tx.Model(&endpointKeyModel{}).Where("tenant_id = ?", tenant.ID).Count(&count).Error; err != nil {
			return fmt.Errorf("count endpoint keys: %w", err)
		}
		if count >= EndpointKeysPerTenantMax {
			return fmt.Errorf("%w: a workspace holds at most %d endpoint keys; delete one first", ErrEndpointKeyInvalid, EndpointKeysPerTenantMax)
		}
		// A prefix is 48 random bits, so a collision is not expected in the
		// life of a deployment; it is still retried rather than reported,
		// because the unique index would otherwise turn it into a 500.
		for attempt := 0; attempt < 3; attempt++ {
			minted, err = auth.MintEndpointKey()
			if err != nil {
				return err
			}
			model = endpointKeyModel{
				ID: id, TenantID: tenant.ID, Name: spec.Name, Prefix: minted.Prefix, Hash: minted.Hash,
				Endpoints: string(endpoints), RateLimitPerMinute: spec.RateLimitPerMinute, Staging: spec.Staging, CreatedAt: time.Now().UTC(),
			}
			var taken int64
			if err := tx.Model(&endpointKeyModel{}).Where("prefix = ?", minted.Prefix).Count(&taken).Error; err != nil {
				return fmt.Errorf("check endpoint key prefix: %w", err)
			}
			if taken == 0 {
				return tx.Create(&model).Error
			}
		}
		return errors.New("could not mint an unused endpoint key prefix")
	})
	if err != nil {
		return EndpointKey{}, "", err
	}
	return endpointKeyFromModel(model), minted.Token, nil
}

// DeleteEndpointKey removes a key. A caller holding it is refused from the
// next request on. An id the tenant does not own is ErrNotFound.
func (store *GORMEndpointKeyStore) DeleteEndpointKey(ctx context.Context, tenant TenantScope, id string) error {
	if err := tenant.validate(); err != nil {
		return err
	}
	return store.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var held endpointKeyModel
		if err := tx.Where("tenant_id = ? AND id = ?", tenant.ID, id).Take(&held).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return fmt.Errorf("%w: endpoint key", ErrNotFound)
			}
			return fmt.Errorf("delete endpoint key: %w", err)
		}
		result := tx.Where("tenant_id = ? AND id = ?", tenant.ID, id).Delete(&endpointKeyModel{})
		if result.Error != nil {
			return fmt.Errorf("delete endpoint key: %w", result.Error)
		}
		if result.RowsAffected == 0 {
			return fmt.Errorf("%w: endpoint key", ErrNotFound)
		}
		// The key's allowance goes with it: the shared rate limit table has no
		// sweeper, and a revoked key's bucket would otherwise stay for good.
		if err := tx.Where("tenant_id = ? AND bucket = ?", tenant.ID, EndpointKeyBucket(held.Prefix)).
			Delete(&ratelimit.BucketModel{}).Error; err != nil {
			return fmt.Errorf("delete endpoint key allowance: %w", err)
		}
		return nil
	})
}

// EndpointKeyBucket names the rate limit bucket a key's own allowance is spent
// from, so the limiter and the revocation that clears it agree.
func EndpointKeyBucket(prefix string) string {
	return "key:" + prefix
}

// VerifyEndpointKey finds the tenant's key a token names and checks its secret.
//
// The lookup is by prefix and tenant together, so another tenant's valid key is
// simply not found: it cannot authenticate here even with the right secret.
func (store *GORMEndpointKeyStore) VerifyEndpointKey(ctx context.Context, tenant TenantScope, token string) (EndpointKey, error) {
	if err := tenant.validate(); err != nil {
		return EndpointKey{}, err
	}
	prefix, secret, ok := auth.SplitEndpointKey(token)
	if !ok {
		return EndpointKey{}, ErrEndpointKeyRefused
	}
	var model endpointKeyModel
	err := store.db.WithContext(ctx).Where("tenant_id = ? AND prefix = ?", tenant.ID, prefix).First(&model).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return EndpointKey{}, ErrEndpointKeyRefused
	}
	if err != nil {
		return EndpointKey{}, fmt.Errorf("read endpoint key: %w", err)
	}
	if !auth.MatchKeySecret(secret, model.Hash) {
		return EndpointKey{}, ErrEndpointKeyRefused
	}
	return endpointKeyFromModel(model), nil
}

// EndpointRateLimit is the per-minute allowance an API Endpoint's own
// rateLimit option sets for each caller, or 0 when it sets none. Values out of
// range count as none, exactly as the pipeline enforces them, so the published
// reference and the limit cannot disagree.
func (binding WebhookBinding) EndpointRateLimit() int {
	options, _ := binding.Parameters["options"].(map[string]any)
	switch value := options["rateLimit"].(type) {
	case float64:
		if value >= 1 && value <= float64(EndpointKeyRateLimitMax) {
			return int(value)
		}
	case int:
		if value >= 1 && value <= EndpointKeyRateLimitMax {
			return value
		}
	case json.Number:
		if parsed, err := value.Int64(); err == nil && parsed >= 1 && parsed <= EndpointKeyRateLimitMax {
			return int(parsed)
		}
	}
	return 0
}
