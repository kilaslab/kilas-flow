package repository

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"sort"
	"strings"
	"time"

	"gorm.io/gorm"

	"github.com/kilaslab/kilas-flow/internal/credentials"
	"github.com/kilaslab/kilas-flow/internal/fielderr"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// CredentialRepository is the persistence seam for stored secrets.
//
// Every method takes a tenant scope, and the encrypted payload only leaves
// this boundary through Resolve, which the runtime calls when it is about to
// authenticate a request. List and Get deliberately cannot return plaintext.
type CredentialRepository interface {
	Create(context.Context, TenantScope, credentials.Record) (credentials.Record, error)
	Update(context.Context, TenantScope, string, credentials.Record) (credentials.Record, error)
	// UpdateRenewedTokens stores what a token endpoint answered to a refresh,
	// as far as it still belongs to the credential, and UpdateConnectedTokens
	// what it answered to a finished sign-in. held is the credential the
	// request was made from.
	UpdateRenewedTokens(ctx context.Context, tenant TenantScope, credentialID string, held HeldCredential, token map[string]string) (record credentials.Record, current bool, err error)
	UpdateConnectedTokens(ctx context.Context, tenant TenantScope, credentialID string, held HeldCredential, token map[string]string) (credentials.Record, error)
	List(context.Context, TenantScope) ([]credentials.Record, error)
	// ListPage is the paginated listing the API serves. List stays for the
	// in-process callers that want every credential in one go.
	ListPage(context.Context, TenantScope, CredentialFilter) (CredentialPage, error)
	Get(context.Context, TenantScope, string) (credentials.Record, error)
	Delete(context.Context, TenantScope, string) error
	// Resolve returns the decrypted payload for runtime use only.
	Resolve(context.Context, TenantScope, string) (credentials.Record, map[string]string, error)
	// ResolveHeld is Resolve without a token refresh, and with what tells
	// later whether the credential is still the one it returned.
	ResolveHeld(context.Context, TenantScope, string) (credentials.Record, map[string]string, HeldCredential, error)
	// RecordCredentialEvent appends to a credential's audit trail, and
	// CredentialEvents reads it back, newest first.
	RecordCredentialEvent(context.Context, TenantScope, CredentialEvent) error
	CredentialEvents(context.Context, TenantScope, string) ([]CredentialEvent, error)
	// FindCredentialEvent returns the newest event of one credential with an
	// action and detail, and whether there is one.
	FindCredentialEvent(ctx context.Context, tenant TenantScope, credentialID, action, detail string) (CredentialEvent, bool, error)
	// CredentialUsers lists the workflows whose draft or published version
	// attaches the credential.
	CredentialUsers(context.Context, TenantScope, string) ([]CredentialUser, error)
}

// HeldCredential is a credential as it was stored when a token request was made
// from it. It holds no plaintext.
type HeldCredential struct{ row credentialModel }

var (
	// ErrCredentialReplaced reports that a finished sign-in was not stored,
	// because the credential names another client or server by now.
	ErrCredentialReplaced = errors.New("the credential was changed meanwhile")
	// ErrCredentialContention reports an update that found the credential
	// changed again each time it was about to be written.
	ErrCredentialContention = errors.New("the credential is being changed by other requests; try again")
)

var errOtherCredential = errors.New("the token request was made from another credential")

// GORMCredentialStore persists credentials with their payload encrypted.
type GORMCredentialStore struct {
	db     *gorm.DB
	cipher *credentials.Cipher
	// external resolves ext:// references held by secret fields. Nil until
	// SetExternalResolver attaches one, and resolution without it fails
	// closed: a reference is never returned as plaintext.
	external *credentials.Resolver
	// resealHook, when set by a test, runs between Reseal opening a row and
	// writing it back.
	resealHook func(credentialID string)
	// updateHook, when set by a test, runs between an update reading the row
	// and writing it back.
	updateHook func()
}

var _ CredentialRepository = (*GORMCredentialStore)(nil)

// NewCredentialStore constructs the credential persistence boundary. Without a
// cipher the store refuses every operation rather than storing plaintext.
func NewCredentialStore(db *gorm.DB, cipher *credentials.Cipher) *GORMCredentialStore {
	return &GORMCredentialStore{db: db, cipher: cipher}
}

// Create seals and stores a new credential.
func (store *GORMCredentialStore) Create(ctx context.Context, tenant TenantScope, record credentials.Record) (credentials.Record, error) {
	if err := store.ready(tenant); err != nil {
		return credentials.Record{}, err
	}
	if err := validateCredential(record, ""); err != nil {
		return credentials.Record{}, err
	}
	id, err := workflow.NewID("cred")
	if err != nil {
		return credentials.Record{}, err
	}
	if err := rejectPlaceholders(record.Type, record.Fields); err != nil {
		return credentials.Record{}, err
	}
	sealed, publicFields, err := store.seal(tenant.ID, id, record.Type, record.Fields)
	if err != nil {
		return credentials.Record{}, err
	}
	domains, err := json.Marshal(normalizeDomains(record.AllowedDomains))
	if err != nil {
		return credentials.Record{}, fmt.Errorf("encode allowed domains: %w", err)
	}
	now := time.Now().UTC()
	model := credentialModel{
		ID: id, TenantID: tenant.ID, Name: strings.TrimSpace(record.Name), Type: record.Type,
		Payload: sealed, PublicFields: publicFields, AllowedDomains: domains, CreatedAt: now, UpdatedAt: now,
	}
	if err := store.db.WithContext(ctx).Create(&model).Error; err != nil {
		return credentials.Record{}, fmt.Errorf("create credential: %w", err)
	}
	store.external.InvalidateTenant(tenant.ID)
	return credentialFromModel(model)
}

// Update replaces a credential's name and the fields and scope the caller sent.
//
// A field the caller did not send keeps its stored value, and so does one left
// at the redaction placeholder: the client was never given a secret, so its
// silence about one is not a request to erase it. Clearing is explicit — an
// empty string for a field. The scope follows the same rule: a nil
// AllowedDomains keeps the stored scope, and only a non-nil empty list makes
// the credential unrestricted, because reading an omitted scope as
// "unrestricted" would let any rename widen where the secret may be sent.
//
// An update that does move where the stored secrets are sent — a base URL or
// host to another server, a wider scope — must send them again, or clear them;
// see credentials.RequireSecretsOnNewTarget.
//
// A credential whose secrets cannot be read any more, because the server runs with
// another encryption key, is updated too, when every secret is sent again. Nothing of
// the old ones is carried over then, and its id stays, so the workflows that use it go
// on. See credentials.RequireEverySecret.
//
// What is written was merged from the row as it was read, so it is written only
// over that same row. One that changed in between (a token refresh stored a
// new refresh token, a Connect finished) is read and merged again: written
// over, the change would be lost, and a lost refresh token is a credential
// that has to be connected again.
func (store *GORMCredentialStore) Update(ctx context.Context, tenant TenantScope, credentialID string, record credentials.Record) (credentials.Record, error) {
	updated, _, err := store.update(ctx, tenant, credentialID, true, func(credentials.Record, map[string]string) (credentials.Record, bool) {
		return record, true
	})
	return updated, err
}

// UpdateRenewedTokens merges token, the answer to a refresh, over the stored
// payload and nothing else: a name or allowed domains edited while the endpoint
// was answering stay.
//
// What no longer belongs to the credential is not written, and current is
// false: somebody finished Connect, cleared the tokens or moved the credential
// meanwhile. See credentials.RenewedTokens. With no token it only answers
// whether the credential still holds the sign-in.
func (store *GORMCredentialStore) UpdateRenewedTokens(ctx context.Context, tenant TenantScope, credentialID string, held HeldCredential, token map[string]string) (credentials.Record, bool, error) {
	var current bool
	record, _, err := store.updateFrom(ctx, tenant, credentialID, held, func(before, stored credentials.Record) (map[string]string, error) {
		var keep map[string]string
		keep, current = credentials.RenewedTokens(before, stored, token)
		return keep, nil
	})
	return record, current && err == nil, err
}

// UpdateConnectedTokens merges token, what a finished sign-in was given, over
// the stored payload and nothing else. ErrCredentialReplaced is the answer
// when the credential names another client or server by now than the one that
// issued it.
func (store *GORMCredentialStore) UpdateConnectedTokens(ctx context.Context, tenant TenantScope, credentialID string, held HeldCredential, token map[string]string) (credentials.Record, error) {
	record, _, err := store.updateFrom(ctx, tenant, credentialID, held, func(before, stored credentials.Record) (map[string]string, error) {
		keep, same := credentials.ConnectedTokens(before, stored, token)
		if !same {
			return nil, ErrCredentialReplaced
		}
		return keep, nil
	})
	return record, err
}

// updateFrom writes the fields that choose picks, given the whole payload as it
// was held and as it is stored. It writes nothing when choose picks none.
func (store *GORMCredentialStore) updateFrom(ctx context.Context, tenant TenantScope, credentialID string, held HeldCredential, choose func(before, stored credentials.Record) (map[string]string, error)) (credentials.Record, bool, error) {
	if err := store.ready(tenant); err != nil {
		return credentials.Record{}, false, err
	}
	if held.row.ID != credentialID || held.row.TenantID != tenant.ID {
		return credentials.Record{}, false, errOtherCredential
	}
	before, fields, err := store.openStored(held.row)
	if err != nil {
		return credentials.Record{}, false, err
	}
	before.Fields = fields
	var refused error
	record, written, err := store.update(ctx, tenant, credentialID, false, func(now credentials.Record, fields map[string]string) (credentials.Record, bool) {
		var chosen map[string]string
		name := now.Name
		now.Fields = fields
		chosen, refused = choose(before, now)
		return credentials.Record{Name: name, Fields: chosen}, refused == nil && len(chosen) > 0
	})
	if err == nil {
		err = refused
	}
	return record, written, err
}

// credentialUpdateAttempts bounds how often an update is merged again because
// the row changed under it. Each round means another writer got its change in,
// so only a storm of writes to one credential reaches the end.
const credentialUpdateAttempts = 20

// update writes the change that change makes of the stored credential and its
// whole payload, references unresolved. change is asked again when the row changed
// before the write, and a change it refuses writes nothing.
//
// replaces says that the change may stand in for secrets that cannot be read any more,
// because the key they were saved with is lost: it is then asked with the fields that
// were stored in the clear, and has to bring every secret again.
func (store *GORMCredentialStore) update(ctx context.Context, tenant TenantScope, credentialID string, replaces bool, change func(credentials.Record, map[string]string) (credentials.Record, bool)) (credentials.Record, bool, error) {
	if err := store.ready(tenant); err != nil {
		return credentials.Record{}, false, err
	}
	for range credentialUpdateAttempts {
		var model credentialModel
		if err := store.db.WithContext(ctx).Where("tenant_id = ? AND id = ?", tenant.ID, credentialID).First(&model).Error; err != nil {
			return credentials.Record{}, false, mapNotFound(err, "credential")
		}
		previous, stored, err := store.openStored(model)
		lost := replaces && credentials.Undecryptable(err)
		if lost {
			previous, err = credentialFromModel(model)
			stored = credentials.ReadableFields(previous)
		}
		if err != nil {
			return credentials.Record{}, false, err
		}
		record, wanted := change(previous, stored)
		if !wanted {
			return previous, false, nil
		}
		if lost {
			if err := credentials.RequireEverySecret(previous, record.Fields); err != nil {
				return credentials.Record{}, false, err
			}
		}
		read := model.Payload
		if err := store.apply(&model, previous, stored, record); err != nil {
			return credentials.Record{}, false, err
		}
		if store.updateHook != nil {
			store.updateHook()
		}
		// Every seal has its own nonce, so the payload that was read names the
		// one write it came from.
		result := store.db.WithContext(ctx).Model(&credentialModel{}).
			Where("tenant_id = ? AND id = ? AND payload = ?", tenant.ID, credentialID, read).
			Select("name", "payload", "public_fields", "allowed_domains", "updated_at").UpdateColumns(&model)
		if result.Error != nil {
			return credentials.Record{}, false, fmt.Errorf("update credential: %w", result.Error)
		}
		if result.RowsAffected == 0 {
			continue
		}
		// The reference a secret field holds may have changed, so cached values
		// resolved under this tenant are dropped rather than trusted.
		store.external.InvalidateTenant(tenant.ID)
		updated, err := credentialFromModel(model)
		return updated, true, err
	}
	return credentials.Record{}, false, ErrCredentialContention
}

// openStored reads a row as a record and as its whole payload, both halves.
func (store *GORMCredentialStore) openStored(model credentialModel) (credentials.Record, map[string]string, error) {
	previous, err := credentialFromModel(model)
	if err != nil {
		return credentials.Record{}, nil, err
	}
	sealed, err := store.cipher.Open(model.Payload, credentials.CredentialAAD(model.TenantID, model.ID, model.Type))
	if err != nil {
		return credentials.Record{}, nil, err
	}
	stored := make(map[string]string, len(sealed)+len(previous.Fields))
	for key, value := range previous.Fields {
		stored[key] = value
	}
	for key, value := range sealed {
		stored[key] = value
	}
	return previous, stored, nil
}

// apply merges record over what a row stores and puts the result in model.
func (store *GORMCredentialStore) apply(model *credentialModel, previous credentials.Record, stored map[string]string, record credentials.Record) error {
	if record.Type != "" && record.Type != model.Type {
		return fielderr.New("type", "Type cannot be changed after a credential is created.")
	}
	record.Type = model.Type

	// The starting point is everything stored, both halves, so an omitted
	// field is kept whichever half it lives in.
	merged := maps.Clone(stored)
	for key, value := range record.Fields {
		if value == credentials.RedactedValue {
			// Kept as stored. A placeholder for a field that holds nothing
			// stays absent rather than becoming its value.
			continue
		}
		merged[key] = value
	}
	// An account recorded for a sign-in this update ends is not carried over.
	credentials.ForgetStaleGoogleAccount(record.Type, previous.Fields, merged)
	// And a generic OAuth2 token issued by a server, client or scope this
	// update replaces is not refreshed against the new one.
	credentials.ForgetStaleOAuth2Tokens(record.Type, stored, merged)
	sent := record.Fields
	record.Fields = merged
	// The stored name is passed so a row older than the name cap can still be
	// updated without renaming it; see credentials.ValidateName.
	if err := validateCredential(record, model.Name); err != nil {
		return err
	}
	// Nor are its stored secrets carried somewhere new: an edit that moves
	// where they are sent (a base URL or host to another server, a token URL to
	// another origin, a wider scope) must send them again. Checked after the
	// payload validates, so a cleared required field is reported as missing
	// rather than as a move. It may clear Connect's tokens in merged.
	scope := previous.AllowedDomains
	if record.AllowedDomains != nil {
		scope = normalizeDomains(record.AllowedDomains)
	}
	if err := credentials.RequireSecretsOnNewTarget(
		credentials.Record{Type: record.Type, Fields: stored, AllowedDomains: previous.AllowedDomains},
		credentials.Record{Type: record.Type, Fields: merged, AllowedDomains: scope},
		sent,
	); err != nil {
		return err
	}

	sealed, publicFields, err := store.seal(model.TenantID, model.ID, record.Type, merged)
	if err != nil {
		return err
	}
	if record.AllowedDomains != nil {
		domains, err := json.Marshal(normalizeDomains(record.AllowedDomains))
		if err != nil {
			return fmt.Errorf("encode allowed domains: %w", err)
		}
		model.AllowedDomains = domains
	}
	model.Name = strings.TrimSpace(record.Name)
	model.Payload = sealed
	model.PublicFields = publicFields
	model.UpdatedAt = time.Now().UTC()
	return nil
}

// List returns every credential in the tenant without any payload.
func (store *GORMCredentialStore) List(ctx context.Context, tenant TenantScope) ([]credentials.Record, error) {
	if err := tenant.validate(); err != nil {
		return nil, err
	}
	var models []credentialModel
	if err := store.db.WithContext(ctx).Where("tenant_id = ?", tenant.ID).Order("name ASC, id ASC").Find(&models).Error; err != nil {
		return nil, fmt.Errorf("list credentials: %w", err)
	}
	records := make([]credentials.Record, 0, len(models))
	for _, model := range models {
		record, err := credentialFromModel(model)
		if err != nil {
			return nil, err
		}
		records = append(records, record)
	}
	return records, nil
}

// CredentialFilter bounds one listing.
type CredentialFilter struct {
	Limit int
	// Cursor continues a previous listing. It is opaque to callers; only
	// ListPage may construct one.
	Cursor string
	// Restricted limits the listing to IDs; with no IDs it lists nothing.
	//
	// The restriction is applied in the query, before the page is cut and its
	// cursor built, because the cursor names the last row of the page: a
	// listing filtered afterwards hands its caller the name and id of a row it
	// was never meant to see. The flag is separate from the slice so that an
	// empty grant cannot be mistaken for no restriction at all.
	Restricted bool
	IDs        []string
}

// CredentialPage is one page of stored credentials.
type CredentialPage struct {
	Credentials []credentials.Record
	NextCursor  string
}

const (
	// DefaultCredentialPageSize and MaxCredentialPageSize bound the listing.
	// Unbounded, one tenant with a thousand credentials made every editor load
	// and decrypt-describe all of them to render a picker.
	DefaultCredentialPageSize = 100
	MaxCredentialPageSize     = 500
)

// ListPage returns one page of credentials, in the listing's own order.
//
// Keyset rather than offset: the cursor pins the last (name, id) pair seen, so
// a credential created or renamed between two pages cannot make a row appear
// twice or disappear — which is exactly what an offset does under a concurrent
// write.
//
// The cursor carries text, not a timestamp, so the zone pitfall the API-key
// cursor has (GORM stamps local time and the driver renders its offset, so a
// normalised-to-UTC cursor binds against a different string and the next page
// comes back empty) cannot arise here.
func (store *GORMCredentialStore) ListPage(ctx context.Context, tenant TenantScope, filter CredentialFilter) (CredentialPage, error) {
	if err := tenant.validate(); err != nil {
		return CredentialPage{}, err
	}
	limit := filter.Limit
	if limit <= 0 {
		limit = DefaultCredentialPageSize
	}
	if limit > MaxCredentialPageSize {
		limit = MaxCredentialPageSize
	}

	if filter.Restricted && len(filter.IDs) == 0 {
		return CredentialPage{Credentials: []credentials.Record{}}, nil
	}
	query := store.db.WithContext(ctx).Where("tenant_id = ?", tenant.ID)
	if filter.Restricted {
		query = query.Where("id IN ?", filter.IDs)
	}
	if filter.Cursor != "" {
		name, id, err := decodeCredentialCursor(filter.Cursor)
		if err != nil {
			return CredentialPage{}, err
		}
		query = query.Where("name > ? OR (name = ? AND id > ?)", name, name, id)
	}

	var models []credentialModel
	// One row past the page is what tells us whether a next page exists,
	// without a second COUNT query over the same predicate.
	if err := query.Order("name ASC, id ASC").Limit(limit + 1).Find(&models).Error; err != nil {
		return CredentialPage{}, fmt.Errorf("list credentials: %w", err)
	}

	page := CredentialPage{}
	if len(models) > limit {
		last := models[limit-1]
		page.NextCursor = encodeCredentialCursor(last.Name, last.ID)
		models = models[:limit]
	}
	page.Credentials = make([]credentials.Record, 0, len(models))
	for _, model := range models {
		record, err := credentialFromModel(model)
		if err != nil {
			return CredentialPage{}, err
		}
		page.Credentials = append(page.Credentials, record)
	}
	return page, nil
}

// encodeCredentialCursor renders the last row a page returned.
func encodeCredentialCursor(name, id string) string {
	return base64.RawURLEncoding.EncodeToString([]byte(name + "\x00" + id))
}

// decodeCredentialCursor reads one back.
//
// A cursor this store did not issue is a bad request, not a server fault: the
// API answers it 400 rather than paging from a position that means nothing.
func decodeCredentialCursor(cursor string) (string, string, error) {
	raw, err := base64.RawURLEncoding.DecodeString(cursor)
	if err != nil {
		return "", "", fmt.Errorf("%w: credential cursor is malformed", ErrInvalidCursor)
	}
	name, id, found := strings.Cut(string(raw), "\x00")
	if !found || id == "" {
		return "", "", fmt.Errorf("%w: credential cursor is malformed", ErrInvalidCursor)
	}
	return name, id, nil
}

// Get returns one credential's metadata without its payload.
func (store *GORMCredentialStore) Get(ctx context.Context, tenant TenantScope, credentialID string) (credentials.Record, error) {
	if err := tenant.validate(); err != nil {
		return credentials.Record{}, err
	}
	var model credentialModel
	if err := store.db.WithContext(ctx).Where("tenant_id = ? AND id = ?", tenant.ID, credentialID).First(&model).Error; err != nil {
		return credentials.Record{}, mapNotFound(err, "credential")
	}
	return credentialFromModel(model)
}

// Resolve returns the decrypted payload. It is the single path by which a
// plaintext secret leaves storage, and only the runtime calls it.
func (store *GORMCredentialStore) Resolve(ctx context.Context, tenant TenantScope, credentialID string) (credentials.Record, map[string]string, error) {
	record, fields, _, err := store.ResolveHeld(ctx, tenant, credentialID)
	return record, fields, err
}

// ResolveHeld is Resolve with what UpdateRenewedTokens and UpdateConnectedTokens
// compare the credential with later.
func (store *GORMCredentialStore) ResolveHeld(ctx context.Context, tenant TenantScope, credentialID string) (credentials.Record, map[string]string, HeldCredential, error) {
	failed := func(err error) (credentials.Record, map[string]string, HeldCredential, error) {
		return credentials.Record{}, nil, HeldCredential{}, err
	}
	if err := store.ready(tenant); err != nil {
		return failed(err)
	}
	var model credentialModel
	if err := store.db.WithContext(ctx).Where("tenant_id = ? AND id = ?", tenant.ID, credentialID).First(&model).Error; err != nil {
		return failed(mapNotFound(err, "credential"))
	}
	// The executor needs the complete payload, so both halves come back.
	record, fields, err := store.openStored(model)
	if err != nil {
		return failed(err)
	}
	record, fields, err = store.resolveExternal(ctx, tenant, record, fields)
	if err != nil {
		return failed(err)
	}
	return record, fields, HeldCredential{row: model}, nil
}

// Delete removes a credential from the tenant.
func (store *GORMCredentialStore) Delete(ctx context.Context, tenant TenantScope, credentialID string) error {
	if err := tenant.validate(); err != nil {
		return err
	}
	result := store.db.WithContext(ctx).Where("tenant_id = ? AND id = ?", tenant.ID, credentialID).Delete(&credentialModel{})
	if result.Error != nil {
		return fmt.Errorf("delete credential: %w", result.Error)
	}
	if result.RowsAffected == 0 {
		return fmt.Errorf("%w: credential", ErrNotFound)
	}
	store.external.InvalidateTenant(tenant.ID)
	return nil
}

func (store *GORMCredentialStore) ready(tenant TenantScope) error {
	if err := tenant.validate(); err != nil {
		return err
	}
	if store.cipher == nil {
		return fmt.Errorf("credential encryption is not configured")
	}
	return nil
}

// seal splits a payload into its sealed and public halves and encodes both.
//
// The sealed half is bound to the row it is written for — tenant, credential
// id and type — so it opens nowhere else: a payload copied into another row by
// someone with write access to the database fails to open there rather than
// authenticating as that credential.
//
// The public half also records which secret fields hold a value, under a key
// no credential type may declare. That is what lets a listing show the mask
// only for a secret that is set without decrypting the payload to find out.
func (store *GORMCredentialStore) seal(tenantID, credentialID, typeID string, fields map[string]string) ([]byte, []byte, error) {
	secret, public := credentials.Split(typeID, fields)
	if err := rejectPublicReferences(typeID, public); err != nil {
		return nil, nil, err
	}
	sealed, err := store.cipher.Seal(secret, credentials.CredentialAAD(tenantID, credentialID, typeID))
	if err != nil {
		return nil, nil, err
	}
	set := make([]string, 0, len(secret))
	for key, value := range secret {
		if value != "" {
			set = append(set, key)
		}
	}
	sort.Strings(set)
	public[credentials.SetSecretsKey] = strings.Join(set, ",")
	publicFields, err := json.Marshal(public)
	if err != nil {
		return nil, nil, fmt.Errorf("encode credential fields: %w", err)
	}
	return sealed, publicFields, nil
}

// rejectPlaceholders refuses a payload that carries the redaction placeholder
// as a value. On create there is no stored value for it to stand for, so the
// only thing it could become is the literal secret — eight bullets that
// authenticate nothing and read back, forever, exactly like a real value.
func rejectPlaceholders(typeID string, fields map[string]string) error {
	keys := make([]string, 0, len(fields))
	for key, value := range fields {
		if value == credentials.RedactedValue {
			keys = append(keys, key)
		}
	}
	if len(keys) == 0 {
		return nil
	}
	sort.Strings(keys)
	return fielderr.New(credentials.FieldPath(keys[0]),
		"%s holds the redaction placeholder, which stands for a stored value, and a new credential has none. Send the real value.",
		credentials.FieldLabel(typeID, keys[0]))
}

// validateCredential checks a record that is about to be stored, and fills in
// what its type reads out of its secret first.
func validateCredential(record credentials.Record, storedName string) error {
	if err := credentials.ValidateName(record.Name, storedName); err != nil {
		return err
	}
	credentials.Complete(record.Type, record.Fields)
	return credentials.Validate(record.Type, record.Fields)
}

func normalizeDomains(domains []string) []string {
	normalized := make([]string, 0, len(domains))
	for _, domain := range domains {
		domain = strings.ToLower(strings.TrimSpace(domain))
		if domain != "" {
			normalized = append(normalized, domain)
		}
	}
	return normalized
}

// credentialFromModel maps storage to a record without its payload. Callers
// that legitimately need plaintext go through Resolve.
func credentialFromModel(model credentialModel) (credentials.Record, error) {
	var domains []string
	if len(model.AllowedDomains) > 0 {
		if err := json.Unmarshal(model.AllowedDomains, &domains); err != nil {
			return credentials.Record{}, fmt.Errorf("decode allowed domains: %w", err)
		}
	}
	public := map[string]string{}
	if len(model.PublicFields) > 0 {
		if err := json.Unmarshal(model.PublicFields, &public); err != nil {
			return credentials.Record{}, fmt.Errorf("decode credential fields: %w", err)
		}
	}
	// The set-secrets bookkeeping is lifted out of the field map, so no
	// reader — Resolve's merge, $credentials, the API — ever sees it as a
	// field. A row written before it existed has none, and SetSecrets stays
	// nil to say so.
	var setSecrets []string
	if raw, recorded := public[credentials.SetSecretsKey]; recorded {
		delete(public, credentials.SetSecretsKey)
		setSecrets = []string{}
		for _, key := range strings.Split(raw, ",") {
			if key != "" {
				setSecrets = append(setSecrets, key)
			}
		}
	}
	// Fields carries only the non-secret half. A caller that needs the secret
	// goes through Resolve, which is the one path that uses the cipher.
	return credentials.Record{
		ID: model.ID, TenantID: model.TenantID, Name: model.Name, Type: model.Type,
		Fields: public, SetSecrets: setSecrets, AllowedDomains: domains,
		CreatedAt: model.CreatedAt, UpdatedAt: model.UpdatedAt,
	}, nil
}

// SetExternalResolver attaches external secret reference resolution to the
// store. Until it is called, any credential holding an ext:// reference fails
// closed on Resolve: the reference is never returned as plaintext, and no new
// route exists by which a secret leaves storage.
func (store *GORMCredentialStore) SetExternalResolver(resolver *credentials.Resolver) {
	store.external = resolver
}

// LookupBinding implements credentials.BindingStore: one tenant's binding by
// name. The tenant scopes the query, so a reference authored under one tenant
// cannot read a secret bound to another — the row is simply not found.
func (store *GORMCredentialStore) LookupBinding(ctx context.Context, tenantID, name string) (credentials.Binding, error) {
	var model secretBindingModel
	if err := store.db.WithContext(ctx).Where("tenant_id = ? AND name = ?", tenantID, name).First(&model).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return credentials.Binding{}, fmt.Errorf("%w: %q", credentials.ErrUnknownBinding, name)
		}
		return credentials.Binding{}, fmt.Errorf("lookup secret binding: %w", err)
	}
	return secretBindingFromModel(model), nil
}

// CreateSecretBinding stores one tenant's manager binding. The row names the
// environment variable holding the manager credential, never the credential.
func (store *GORMCredentialStore) CreateSecretBinding(ctx context.Context, tenant TenantScope, binding credentials.Binding) (credentials.Binding, error) {
	if err := tenant.validate(); err != nil {
		return credentials.Binding{}, err
	}
	binding.TenantID = tenant.ID
	binding.Name = strings.TrimSpace(binding.Name)
	binding.Provider = strings.TrimSpace(binding.Provider)
	binding.Address = strings.TrimSpace(binding.Address)
	binding.TokenEnv = strings.TrimSpace(binding.TokenEnv)
	if err := binding.Validate(); err != nil {
		return credentials.Binding{}, err
	}
	id, err := workflow.NewID("sbnd")
	if err != nil {
		return credentials.Binding{}, err
	}
	now := time.Now().UTC()
	model := secretBindingModel{
		ID: id, TenantID: tenant.ID, Name: binding.Name, Provider: binding.Provider,
		Address: binding.Address, TokenEnv: binding.TokenEnv, CreatedAt: now, UpdatedAt: now,
	}
	if err := store.db.WithContext(ctx).Create(&model).Error; err != nil {
		return credentials.Binding{}, fmt.Errorf("create secret binding: %w", err)
	}
	store.external.InvalidateBinding(tenant.ID, binding.Name)
	return secretBindingFromModel(model), nil
}

// GetSecretBinding returns one tenant's binding without any secret: the row
// holds none, only the variable naming it.
func (store *GORMCredentialStore) GetSecretBinding(ctx context.Context, tenant TenantScope, name string) (credentials.Binding, error) {
	if err := tenant.validate(); err != nil {
		return credentials.Binding{}, err
	}
	return store.LookupBinding(ctx, tenant.ID, name)
}

// ListSecretBindings returns every binding of one tenant.
func (store *GORMCredentialStore) ListSecretBindings(ctx context.Context, tenant TenantScope) ([]credentials.Binding, error) {
	if err := tenant.validate(); err != nil {
		return nil, err
	}
	var models []secretBindingModel
	if err := store.db.WithContext(ctx).Where("tenant_id = ?", tenant.ID).Order("name ASC").Find(&models).Error; err != nil {
		return nil, fmt.Errorf("list secret bindings: %w", err)
	}
	bindings := make([]credentials.Binding, 0, len(models))
	for _, model := range models {
		bindings = append(bindings, secretBindingFromModel(model))
	}
	return bindings, nil
}

// UpdateSecretBinding replaces a binding's provider, address and manager
// credential variable. The name is the identity references use, so renaming
// is refused: every ext://<name>/… stored anywhere would otherwise dangle.
func (store *GORMCredentialStore) UpdateSecretBinding(ctx context.Context, tenant TenantScope, name string, binding credentials.Binding) (credentials.Binding, error) {
	if err := tenant.validate(); err != nil {
		return credentials.Binding{}, err
	}
	var model secretBindingModel
	if err := store.db.WithContext(ctx).Where("tenant_id = ? AND name = ?", tenant.ID, name).First(&model).Error; err != nil {
		return credentials.Binding{}, mapNotFound(err, "secret binding")
	}
	if binding.Name != "" && binding.Name != name {
		return credentials.Binding{}, fmt.Errorf("secret binding %q cannot be renamed to %q", name, binding.Name)
	}
	binding.TenantID = tenant.ID
	binding.Name = name
	binding.Provider = strings.TrimSpace(binding.Provider)
	binding.Address = strings.TrimSpace(binding.Address)
	binding.TokenEnv = strings.TrimSpace(binding.TokenEnv)
	if err := binding.Validate(); err != nil {
		return credentials.Binding{}, err
	}
	model.Provider = binding.Provider
	model.Address = binding.Address
	model.TokenEnv = binding.TokenEnv
	model.UpdatedAt = time.Now().UTC()
	if err := store.db.WithContext(ctx).Save(&model).Error; err != nil {
		return credentials.Binding{}, fmt.Errorf("update secret binding: %w", err)
	}
	store.external.InvalidateBinding(tenant.ID, name)
	return secretBindingFromModel(model), nil
}

// DeleteSecretBinding removes one tenant's binding. Cached values it supplied
// are dropped, so the next Resolve fails closed rather than serving a secret
// whose binding no longer exists.
func (store *GORMCredentialStore) DeleteSecretBinding(ctx context.Context, tenant TenantScope, name string) error {
	if err := tenant.validate(); err != nil {
		return err
	}
	result := store.db.WithContext(ctx).Where("tenant_id = ? AND name = ?", tenant.ID, name).Delete(&secretBindingModel{})
	if result.Error != nil {
		return fmt.Errorf("delete secret binding: %w", result.Error)
	}
	if result.RowsAffected == 0 {
		return fmt.Errorf("%w: secret binding", ErrNotFound)
	}
	store.external.InvalidateBinding(tenant.ID, name)
	return nil
}

// resolveExternal resolves ext:// references after decryption and before the
// plaintext leaves storage, so the one documented exit path stays the one
// exit path. Values are replaced in the returned map only: the stored row
// keeps the sealed reference, and a failure anywhere returns no fields at
// all rather than a half-resolved payload or the reference as plaintext.
func (store *GORMCredentialStore) resolveExternal(ctx context.Context, tenant TenantScope, record credentials.Record, fields map[string]string) (credentials.Record, map[string]string, error) {
	referenced := false
	for _, value := range fields {
		if credentials.IsReference(value) {
			referenced = true
			break
		}
	}
	if !referenced {
		return record, fields, nil
	}
	if store.external == nil {
		return credentials.Record{}, nil, fmt.Errorf("credential %q holds an external reference but no secret manager is configured", record.Name)
	}
	resolved := make(map[string]string, len(fields))
	for key, value := range fields {
		fetched, err := store.external.ResolveField(ctx, tenant.ID, value)
		if err != nil {
			return credentials.Record{}, nil, err
		}
		resolved[key] = fetched
	}
	return record, resolved, nil
}

// rejectPublicReferences refuses an ext:// value in a non-secret field. Public
// fields are stored in plaintext, so a reference there would disclose the
// binding path to any reader — and a secret reachable without the Resolve
// path is not a secret at all.
func rejectPublicReferences(typeID string, public map[string]string) error {
	for key, value := range public {
		if credentials.IsReference(value) {
			return fielderr.New(credentials.FieldPath(key),
				"%s is not a secret field, so it cannot hold an external reference. Put the reference in a secret field.",
				credentials.FieldLabel(typeID, key))
		}
	}
	return nil
}

func secretBindingFromModel(model secretBindingModel) credentials.Binding {
	return credentials.Binding{
		TenantID: model.TenantID, Name: model.Name, Provider: model.Provider,
		Address: model.Address, TokenEnv: model.TokenEnv,
	}
}
