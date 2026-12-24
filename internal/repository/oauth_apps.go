package repository

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/schema"

	"github.com/kilaslab/kilas-flow/internal/auth"
	"github.com/kilaslab/kilas-flow/internal/embed"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// oauthClientModel is an app that registered itself. It belongs to no tenant:
// it registers before anybody has signed in, and proves nothing by it.
type oauthClientModel struct {
	ID           string    `gorm:"primaryKey;size:64"`
	Name         string    `gorm:"not null;size:255"`
	RedirectURIs string    `gorm:"column:redirect_uris;not null;type:text"`
	CreatedAt    time.Time `gorm:"not null;index:idx_oauth_clients_approved,priority:2"`
	// ApprovedAt is when somebody last let the app in.
	ApprovedAt *time.Time `gorm:"index:idx_oauth_clients_approved,priority:1"`
}

// oauthRequestModel is an app waiting for a person to say yes or no.
type oauthRequestModel struct {
	IDHash      string    `gorm:"primaryKey;size:64"`
	ClientID    string    `gorm:"not null;size:1024"`
	ClientName  string    `gorm:"not null;size:255"`
	RedirectURI string    `gorm:"column:redirect_uri;not null;size:1024"`
	State       string    `gorm:"not null;type:text"`
	Challenge   string    `gorm:"not null;size:64"`
	Resource    string    `gorm:"not null;size:1024"`
	Scopes      string    `gorm:"not null;size:255"`
	AskedBy     string    `gorm:"not null;size:128"`
	CreatedAt   time.Time `gorm:"not null"`
	ExpiresAt   time.Time `gorm:"not null;index:idx_oauth_requests_expires_at"`
}

// oauthGrantModel is what a person allowed an app, from that moment on.
type oauthGrantModel struct {
	ID       string `gorm:"primaryKey;size:64"`
	TenantID string `gorm:"not null;size:64;index:idx_oauth_grants_tenant"`
	UserID   string `gorm:"not null;size:64"`
	// UserVersion is auth.UserVersion of the account when it allowed the app.
	UserVersion   string     `gorm:"not null;size:64"`
	ClientID      string     `gorm:"not null;size:1024"`
	ClientName    string     `gorm:"not null;size:255"`
	RedirectURI   string     `gorm:"column:redirect_uri;not null;size:1024"`
	Resource      string     `gorm:"not null;size:1024"`
	Scopes        string     `gorm:"not null;size:255"`
	CodeHash      string     `gorm:"not null;size:64;uniqueIndex:uidx_oauth_grants_code"`
	Challenge     string     `gorm:"not null;size:64"`
	CodeExpiresAt time.Time  `gorm:"not null"`
	CodeUsedAt    *time.Time // nil until the app came for its first token
	// FamilyHash is of the part all refresh tokens of the grant share, and nil
	// until there is one.
	FamilyHash *string `gorm:"size:64;uniqueIndex:uidx_oauth_grants_family"`
	// Generation is that of the newest refresh token.
	Generation int64 `gorm:"not null;default:0"`
	RotatedAt  *time.Time
	CreatedAt  time.Time `gorm:"not null"`
	LastUsedAt *time.Time
	ExpiresAt  time.Time `gorm:"not null;index:idx_oauth_grants_expires_at"`
	RevokedAt  *time.Time
}

// oauthTokenModel is one token an app holds, by its hash.
type oauthTokenModel struct {
	TokenHash  string    `gorm:"primaryKey;size:64"`
	TenantID   string    `gorm:"not null;size:64;index:idx_oauth_tokens_tenant"`
	GrantID    string    `gorm:"not null;size:64;index:idx_oauth_tokens_grant"`
	Kind       string    `gorm:"not null;size:16"`
	Generation int64     `gorm:"not null"`
	CreatedAt  time.Time `gorm:"not null"`
	ExpiresAt  time.Time `gorm:"not null;index:idx_oauth_tokens_expires_at"`
}

func (oauthClientModel) TableName(namer schema.Namer) string {
	return namer.TableName("oauth_clients")
}

func (oauthRequestModel) TableName(namer schema.Namer) string {
	return namer.TableName("oauth_requests")
}

func (oauthGrantModel) TableName(namer schema.Namer) string {
	return namer.TableName("oauth_grants")
}

func (oauthTokenModel) TableName(namer schema.Namer) string {
	return namer.TableName("oauth_tokens")
}

// The two kinds of token.
const (
	OAuthAccess  = "access"
	OAuthRefresh = "refresh"
)

const (
	// maxUnapprovedOAuthClients and maxOAuthRequests bound what somebody who
	// never signs in can make the database hold. The oldest gives way to the
	// newest: refusing the newest would let a flood keep everybody else out.
	maxUnapprovedOAuthClients = 1000
	maxOAuthRequests          = 1000
	// maxApprovedOAuthClients bounds the apps somebody did let in and that have
	// no access any more. Those that have it stay beyond it: there are no more
	// of them than MaxOAuthGrantsPerTenant allows.
	maxApprovedOAuthClients = 10_000
	// MaxOAuthGrantsPerTenant is how many apps one workspace can have connected.
	MaxOAuthGrantsPerTenant = 200
	// keptOAuthGenerations is how many used refresh tokens of a grant are kept.
	// An older one is known by its family.
	keptOAuthGenerations = 5
	// forgottenOAuthGeneration is that of a refresh token whose row is gone. No
	// grant is ever at it, nor one before it.
	forgottenOAuthGeneration = -2
	// unapprovedOAuthClientLife is how long an app nobody let in is kept, and
	// idleOAuthClientLife one that somebody did, long ago.
	unapprovedOAuthClientLife = 24 * time.Hour
	idleOAuthClientLife       = 180 * 24 * time.Hour
	// endedOAuthGrantLife is how long an ended grant is kept, so a code or a
	// token of it that turns up again is still told from one nobody made.
	endedOAuthGrantLife = 24 * time.Hour
)

// ErrOAuthReused reports a code or a refresh token that was used before. What
// it had given is withdrawn by then.
var ErrOAuthReused = errors.New("the credential was used before")

// ErrOAuthGrantsFull reports a workspace with as many connected apps as it can
// have.
var ErrOAuthGrantsFull = errors.New("the workspace has as many connected apps as it can")

// livingOAuthGrant matches a grant that has not ended. It takes the time.
const livingOAuthGrant = "revoked_at IS NULL AND expires_at > ?"

// OAuthClient is a registered app.
type OAuthClient struct {
	ID           string
	Name         string
	RedirectURIs []string
	CreatedAt    time.Time
}

// OAuthRequest is what an app asked for, waiting for an answer.
type OAuthRequest struct {
	IDHash      string
	ClientID    string
	ClientName  string
	RedirectURI string
	State       string
	Challenge   string
	Resource    string
	Scopes      []embed.Scope
	// AskedBy is the account or the network it came from.
	AskedBy   string
	ExpiresAt time.Time
}

// OAuthGrant is what a person allowed an app.
type OAuthGrant struct {
	ID          string
	TenantID    string
	UserID      string
	UserVersion string
	// Email is the account's, and is filled in by ListOAuthGrants alone.
	Email         string
	ClientID      string
	ClientName    string
	RedirectURI   string
	Resource      string
	Scopes        []embed.Scope
	CodeHash      string
	Challenge     string
	CodeExpiresAt time.Time
	CodeUsedAt    *time.Time
	Generation    int64
	RotatedAt     *time.Time
	CreatedAt     time.Time
	LastUsedAt    *time.Time
	ExpiresAt     time.Time
	RevokedAt     *time.Time
}

// Reused says whether a refresh token of a grant that has not ended was used
// before, and longer ago than grace, in which an app that lost the answer may
// ask again. Refresh ends the grant for it. Once true, it stays true.
func (grant OAuthGrant) Reused(token OAuthToken, now time.Time, grace time.Duration) bool {
	if token.Kind != OAuthRefresh || grant.RevokedAt != nil || !grant.ExpiresAt.After(now) {
		return false
	}
	late := grant.RotatedAt == nil || !grant.RotatedAt.After(now.Add(-grace))
	return token.Generation < grant.Generation-1 || token.Generation == grant.Generation-1 && late
}

// OAuthToken is one stored token.
type OAuthToken struct {
	Hash       string
	GrantID    string
	Kind       string
	Generation int64
	ExpiresAt  time.Time
}

// OAuthPair is the two tokens an app gets at a time, by their hashes.
type OAuthPair struct {
	AccessHash  string
	RefreshHash string
	// FamilyHash is of the refresh token's family. UseCode stores it, and it
	// stays the same from then on.
	FamilyHash     string
	AccessExpires  time.Time
	RefreshExpires time.Time
}

// GORMOAuthStore keeps the apps that sign in to /mcp.
type GORMOAuthStore struct {
	db  *gorm.DB
	now func() time.Time
}

// NewOAuthStore builds the store over an open database.
func NewOAuthStore(db *gorm.DB) *GORMOAuthStore {
	return &GORMOAuthStore{db: db, now: func() time.Time { return time.Now().UTC() }}
}

// WithClock replaces the store's clock, for a test of what runs out.
func (store *GORMOAuthStore) WithClock(now func() time.Time) *GORMOAuthStore {
	if now != nil {
		store.now = func() time.Time { return now().UTC() }
	}
	return store
}

// CreateClient stores an app that registered itself. It never refuses one: past
// the limits an older app gives way, but none that has access.
func (store *GORMOAuthStore) CreateClient(ctx context.Context, client OAuthClient) (OAuthClient, error) {
	redirects, err := json.Marshal(client.RedirectURIs)
	if err != nil {
		return OAuthClient{}, fmt.Errorf("encode redirect addresses: %w", err)
	}
	id, err := workflow.NewID("app")
	if err != nil {
		return OAuthClient{}, err
	}
	client.ID, client.CreatedAt = id, store.now()
	err = store.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var unapproved, approved int64
		if err := tx.Model(&oauthClientModel{}).Where("approved_at IS NULL").Count(&unapproved).Error; err != nil {
			return err
		}
		if err := dropOldest(tx, &oauthClientModel{}, "id", "created_at", unapproved-maxUnapprovedOAuthClients+1,
			"approved_at IS NULL"); err != nil {
			return err
		}
		if err := tx.Model(&oauthClientModel{}).Where("approved_at IS NOT NULL").Count(&approved).Error; err != nil {
			return err
		}
		if err := dropOldest(tx, &oauthClientModel{}, "id", "approved_at", approved-maxApprovedOAuthClients,
			"approved_at IS NOT NULL AND id NOT IN (?)", connectedClients(tx, client.CreatedAt)); err != nil {
			return err
		}
		return tx.Create(&oauthClientModel{
			ID: client.ID, Name: client.Name, RedirectURIs: string(redirects), CreatedAt: client.CreatedAt,
		}).Error
	})
	if err != nil {
		return OAuthClient{}, fmt.Errorf("register an app: %w", err)
	}
	return client, nil
}

// connectedClients selects the ids of the apps that have a grant that lives.
func connectedClients(tx *gorm.DB, now time.Time) *gorm.DB {
	return tx.Model(&oauthGrantModel{}).Select("client_id").Where(livingOAuthGrant, now)
}

// dropOldest deletes up to amount of the rows that match, the oldest first.
func dropOldest(tx *gorm.DB, model any, key, age string, amount int64, match string, args ...any) error {
	if amount <= 0 {
		return nil
	}
	var oldest []string
	if err := tx.Model(model).Where(match, args...).Order(age+" ASC").Limit(int(amount)).Pluck(key, &oldest).Error; err != nil {
		return err
	}
	if len(oldest) == 0 {
		return nil
	}
	return tx.Where(key+" IN ?", oldest).Delete(model).Error
}

// GetClient reads a registered app.
func (store *GORMOAuthStore) GetClient(ctx context.Context, id string) (OAuthClient, error) {
	var model oauthClientModel
	if err := store.db.WithContext(ctx).Where("id = ?", id).First(&model).Error; err != nil {
		return OAuthClient{}, oauthReadProblem(err, "read an app")
	}
	client := OAuthClient{ID: model.ID, Name: model.Name, CreatedAt: model.CreatedAt}
	if err := json.Unmarshal([]byte(model.RedirectURIs), &client.RedirectURIs); err != nil {
		return OAuthClient{}, fmt.Errorf("read an app: %w", err)
	}
	return client, nil
}

// SaveRequest stores what an app asked for until somebody answers it.
func (store *GORMOAuthStore) SaveRequest(ctx context.Context, request OAuthRequest) error {
	err := store.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := roomForRequest(tx, store.now()); err != nil {
			return err
		}
		return tx.Create(&oauthRequestModel{
			IDHash: request.IDHash, ClientID: request.ClientID, ClientName: request.ClientName,
			RedirectURI: request.RedirectURI, State: request.State, Challenge: request.Challenge,
			Resource: request.Resource, Scopes: *formatScopes(request.Scopes), AskedBy: request.AskedBy,
			CreatedAt: store.now(), ExpiresAt: request.ExpiresAt,
		}).Error
	})
	if err != nil {
		return fmt.Errorf("keep an app's request: %w", err)
	}
	return nil
}

// roomForRequest deletes a request when as many wait as can.
//
// Whoever asks the most gives way, not whoever has waited longest: a flood would
// push out everybody else's before its own. It comes from one place or is of one
// app, whichever stands out more. Within that the other counts, because behind
// a proxy everybody is one place, and Claude is one app for all who use it.
func roomForRequest(tx *gorm.DB, now time.Time) error {
	waiting := func() (held int64, err error) {
		err = tx.Model(&oauthRequestModel{}).Count(&held).Error
		return held, err
	}
	held, err := waiting()
	if err != nil || held < maxOAuthRequests {
		return err
	}
	if err := tx.Where("expires_at <= ?", now).Delete(&oauthRequestModel{}).Error; err != nil {
		return err
	}
	if held, err = waiting(); err != nil || held < maxOAuthRequests {
		return err
	}
	type share struct {
		Name string
		Held int64
	}
	most := func(column, match string, args ...any) (found share, err error) {
		err = tx.Model(&oauthRequestModel{}).Select(column+" AS name, COUNT(*) AS held").Where(match, args...).
			Group(column).Order("COUNT(*) DESC, MIN(created_at) ASC").Limit(1).Scan(&found).Error
		return found, err
	}
	place, err := most("asked_by", "1 = 1")
	if err != nil {
		return err
	}
	app, err := most("client_id", "1 = 1")
	if err != nil {
		return err
	}
	if place.Held >= app.Held {
		app, err = most("client_id", "asked_by = ?", place.Name)
	} else {
		place, err = most("asked_by", "client_id = ?", app.Name)
	}
	if err != nil {
		return err
	}
	return dropOldest(tx, &oauthRequestModel{}, "id_hash", "created_at", held-maxOAuthRequests+1,
		"asked_by = ? AND client_id = ?", place.Name, app.Name)
}

// GetRequest reads a request that still waits. One that ran out, was answered
// or never was is ErrNotFound.
func (store *GORMOAuthStore) GetRequest(ctx context.Context, idHash string) (OAuthRequest, error) {
	var model oauthRequestModel
	if err := store.db.WithContext(ctx).
		Where("id_hash = ? AND expires_at > ?", idHash, store.now()).First(&model).Error; err != nil {
		return OAuthRequest{}, oauthReadProblem(err, "read an app's request")
	}
	return OAuthRequest{
		IDHash: model.IDHash, ClientID: model.ClientID, ClientName: model.ClientName,
		RedirectURI: model.RedirectURI, State: model.State, Challenge: model.Challenge,
		Resource: model.Resource, Scopes: parseScopes(model.Scopes), ExpiresAt: model.ExpiresAt,
	}, nil
}

// AnswerRequest takes a request away and, when grant is not nil, stores what
// was allowed. Of two answers to one request the second is ErrNotFound.
//
// A yes of an account that is not any more what it was when the person signed
// in is auth.ErrUnauthenticated, and one too many for the workspace is
// ErrOAuthGrantsFull. The request goes on waiting then.
func (store *GORMOAuthStore) AnswerRequest(ctx context.Context, idHash string, grant *OAuthGrant) error {
	now := store.now()
	err := store.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		taken := tx.Where("id_hash = ? AND expires_at > ?", idHash, now).Delete(&oauthRequestModel{})
		if taken.Error != nil {
			return taken.Error
		}
		if taken.RowsAffected != 1 {
			return ErrNotFound
		}
		if grant == nil {
			return nil
		}
		if err := mayGrant(tx, *grant, now); err != nil {
			return err
		}
		id, err := workflow.NewID("grant")
		if err != nil {
			return err
		}
		if err := tx.Create(&oauthGrantModel{
			ID: id, TenantID: grant.TenantID, UserID: grant.UserID, UserVersion: grant.UserVersion,
			ClientID: grant.ClientID, ClientName: grant.ClientName, RedirectURI: grant.RedirectURI,
			Resource: grant.Resource, Scopes: *formatScopes(grant.Scopes),
			CodeHash: grant.CodeHash, Challenge: grant.Challenge, CodeExpiresAt: grant.CodeExpiresAt,
			CreatedAt: now, ExpiresAt: grant.CodeExpiresAt,
		}).Error; err != nil {
			return err
		}
		// An app known by the address of its own document has no row here.
		return tx.Model(&oauthClientModel{}).Where("id = ?", grant.ClientID).Update("approved_at", now).Error
	})
	if err != nil {
		return fmt.Errorf("answer an app's request: %w", err)
	}
	return nil
}

// mayGrant says whether an account can let one more app in to its workspace.
func mayGrant(tx *gorm.DB, grant OAuthGrant, now time.Time) error {
	// The account is held as it is until the grant is stored. Disabling it ends
	// the grants there are, and would miss this one.
	var user userModel
	if err := tx.Clauses(clause.Locking{Strength: "SHARE"}).
		Where("tenant_id = ? AND id = ?", grant.TenantID, grant.UserID).First(&user).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return auth.ErrUnauthenticated
		}
		return err
	}
	if !sameAccount(user, grant.UserVersion) {
		return auth.ErrUnauthenticated
	}
	var held int64
	if err := tx.Model(&oauthGrantModel{}).Where("tenant_id = ? AND "+livingOAuthGrant, grant.TenantID, now).Count(&held).Error; err != nil {
		return err
	}
	if held >= MaxOAuthGrantsPerTenant {
		return ErrOAuthGrantsFull
	}
	return nil
}

// endUserGrants ends what an account allowed, for good.
func endUserGrants(tx *gorm.DB, tenant TenantScope, userID string, now time.Time) error {
	return tx.Model(&oauthGrantModel{}).
		Where("tenant_id = ? AND user_id = ? AND revoked_at IS NULL", tenant.ID, userID).Update("revoked_at", now).Error
}

// GrantByCode reads the grant an authorization code belongs to, whatever has
// become of either.
func (store *GORMOAuthStore) GrantByCode(ctx context.Context, codeHash string) (OAuthGrant, error) {
	return store.grantWhere(ctx, "code_hash = ?", codeHash)
}

func (store *GORMOAuthStore) grantWhere(ctx context.Context, match string, value string) (OAuthGrant, error) {
	var model oauthGrantModel
	if err := store.db.WithContext(ctx).Where(match, value).First(&model).Error; err != nil {
		return OAuthGrant{}, oauthReadProblem(err, "read an app's grant")
	}
	return grantFromModel(model), nil
}

// UseCode takes the first tokens of a grant. A second use, and one that comes
// at the same moment, ends the grant and is ErrOAuthReused: somebody else has
// the code too, and which of the two is the app can't be told.
func (store *GORMOAuthStore) UseCode(ctx context.Context, grant OAuthGrant, pair OAuthPair) error {
	now, reused := store.now(), false
	err := store.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		used := tx.Model(&oauthGrantModel{}).
			Where("id = ? AND code_used_at IS NULL AND revoked_at IS NULL", grant.ID).
			Updates(map[string]any{
				"code_used_at": now, "family_hash": pair.FamilyHash, "generation": 1, "rotated_at": now, "expires_at": pair.RefreshExpires,
			})
		if used.Error != nil {
			return used.Error
		}
		if used.RowsAffected != 1 {
			reused = true
			return endGrant(tx, grant.ID, now)
		}
		return savePair(tx, grant, pair, 1, now)
	})
	if err != nil {
		return fmt.Errorf("use an authorization code: %w", err)
	}
	if reused {
		return ErrOAuthReused
	}
	return nil
}

// Refresh takes the next tokens of a grant with a refresh token of it.
//
// The newest refresh token moves the grant one generation on. The one before it
// still gets tokens for grace after that: an app whose answer was lost asks
// again. They are of the same generation as the lost ones, so when the app and
// somebody else hold one each, the second of them to come back is the reuse
// this looks for. Anything older ends the grant, and is ErrOAuthReused.
func (store *GORMOAuthStore) Refresh(ctx context.Context, grant OAuthGrant, token OAuthToken, pair OAuthPair, grace time.Duration) error {
	now, reused := store.now(), false
	err := store.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		next := token.Generation + 1
		moved := tx.Model(&oauthGrantModel{}).
			Where("id = ? AND generation = ? AND revoked_at IS NULL", grant.ID, token.Generation).
			Updates(map[string]any{"generation": next, "rotated_at": now, "expires_at": pair.RefreshExpires})
		if moved.Error != nil {
			return moved.Error
		}
		if moved.RowsAffected != 1 {
			again := tx.Model(&oauthGrantModel{}).
				Where("id = ? AND generation = ? AND rotated_at > ? AND revoked_at IS NULL", grant.ID, next, now.Add(-grace)).
				Update("expires_at", pair.RefreshExpires)
			if again.Error != nil {
				return again.Error
			}
			if again.RowsAffected != 1 {
				reused = true
				return endGrant(tx, grant.ID, now)
			}
		}
		if err := savePair(tx, grant, pair, next, now); err != nil {
			return err
		}
		// An app that refreshes every hour for years would leave a pair of rows
		// each time.
		return tx.Where("grant_id = ? AND ((kind = ? AND expires_at <= ?) OR (kind = ? AND generation < ?))",
			grant.ID, OAuthAccess, now, OAuthRefresh, next-keptOAuthGenerations).Delete(&oauthTokenModel{}).Error
	})
	if err != nil {
		return fmt.Errorf("refresh an app's tokens: %w", err)
	}
	if reused {
		return ErrOAuthReused
	}
	return nil
}

func savePair(tx *gorm.DB, grant OAuthGrant, pair OAuthPair, generation int64, now time.Time) error {
	return tx.Create([]oauthTokenModel{
		{TokenHash: pair.AccessHash, TenantID: grant.TenantID, GrantID: grant.ID, Kind: OAuthAccess, Generation: generation, CreatedAt: now, ExpiresAt: pair.AccessExpires},
		{TokenHash: pair.RefreshHash, TenantID: grant.TenantID, GrantID: grant.ID, Kind: OAuthRefresh, Generation: generation, CreatedAt: now, ExpiresAt: pair.RefreshExpires},
	}).Error
}

func endGrant(tx *gorm.DB, id string, now time.Time) error {
	return tx.Model(&oauthGrantModel{}).Where("id = ? AND revoked_at IS NULL", id).Update("revoked_at", now).Error
}

// FindToken reads a token and its grant, whatever has become of either.
func (store *GORMOAuthStore) FindToken(ctx context.Context, hash string) (OAuthToken, OAuthGrant, error) {
	var model oauthTokenModel
	if err := store.db.WithContext(ctx).Where("token_hash = ?", hash).First(&model).Error; err != nil {
		return OAuthToken{}, OAuthGrant{}, oauthReadProblem(err, "read an app's token")
	}
	grant, err := store.grantWhere(ctx, "id = ?", model.GrantID)
	if err != nil {
		return OAuthToken{}, OAuthGrant{}, err
	}
	return OAuthToken{
		Hash: model.TokenHash, GrantID: model.GrantID, Kind: model.Kind, Generation: model.Generation, ExpiresAt: model.ExpiresAt,
	}, grant, nil
}

// FindRefresh is FindToken for a refresh token, which is known by its family
// too: one that was used so long ago that its row is gone is still a token of
// its grant that was used before.
func (store *GORMOAuthStore) FindRefresh(ctx context.Context, hash, familyHash string) (OAuthToken, OAuthGrant, error) {
	token, grant, err := store.FindToken(ctx, hash)
	if !errors.Is(err, ErrNotFound) {
		return token, grant, err
	}
	if grant, err = store.grantWhere(ctx, "family_hash = ?", familyHash); err != nil {
		return OAuthToken{}, OAuthGrant{}, err
	}
	return OAuthToken{Hash: hash, GrantID: grant.ID, Kind: OAuthRefresh, Generation: forgottenOAuthGeneration}, grant, nil
}

// DropToken deletes one token.
func (store *GORMOAuthStore) DropToken(ctx context.Context, hash string) error {
	if err := store.db.WithContext(ctx).Where("token_hash = ?", hash).Delete(&oauthTokenModel{}).Error; err != nil {
		return fmt.Errorf("drop an app's token: %w", err)
	}
	return nil
}

// Stands says whether what a grant allows is still allowed: not ended, and
// given by an account that is as it was then. That is what a browser session is
// asked too, so whatever ends the one ends the other.
//
// Its error is auth.ErrUnauthenticated, or wraps ErrUnavailable when the
// account could not be read.
func (store *GORMOAuthStore) Stands(ctx context.Context, grant OAuthGrant) error {
	if grant.RevokedAt != nil || !grant.ExpiresAt.After(store.now()) {
		return auth.ErrUnauthenticated
	}
	var user userModel
	if err := store.db.WithContext(ctx).
		Where("tenant_id = ? AND id = ?", grant.TenantID, grant.UserID).First(&user).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return auth.ErrUnauthenticated
		}
		return fmt.Errorf("read an app's account: %w: %w", ErrUnavailable, err)
	}
	if !sameAccount(user, grant.UserVersion) {
		return auth.ErrUnauthenticated
	}
	return nil
}

func sameAccount(user userModel, version string) bool {
	return user.DisabledAt == nil && auth.UserVersion(user.PasswordHash, false) == version
}

// Touch notes that a grant was used, at most once a minute like an API key's.
func (store *GORMOAuthStore) Touch(ctx context.Context, grant OAuthGrant) {
	now := store.now()
	if grant.LastUsedAt != nil && now.Sub(*grant.LastUsedAt) < lastUsedResolution {
		return
	}
	// Best effort: an app that was let in must not be refused because writing
	// that down failed.
	_ = store.db.WithContext(ctx).Model(&oauthGrantModel{}).Where("id = ?", grant.ID).Update("last_used_at", now).Error
}

// ListGrants returns the apps that have access to a tenant now, newest first.
func (store *GORMOAuthStore) ListGrants(ctx context.Context, tenant TenantScope) ([]OAuthGrant, error) {
	if err := tenant.validate(); err != nil {
		return nil, err
	}
	var models []oauthGrantModel
	if err := store.db.WithContext(ctx).
		Where("tenant_id = ? AND code_used_at IS NOT NULL AND "+livingOAuthGrant, tenant.ID, store.now()).
		Order("created_at DESC, id DESC").Find(&models).Error; err != nil {
		return nil, fmt.Errorf("list connected apps: %w", err)
	}
	var users []userModel
	if err := store.db.WithContext(ctx).Where("tenant_id = ?", tenant.ID).Find(&users).Error; err != nil {
		return nil, fmt.Errorf("list connected apps: %w", err)
	}
	accounts := make(map[string]userModel, len(users))
	for _, user := range users {
		accounts[user.ID] = user
	}
	grants := make([]OAuthGrant, 0, len(models))
	for _, model := range models {
		user, found := accounts[model.UserID]
		if !found || !sameAccount(user, model.UserVersion) {
			continue
		}
		grant := grantFromModel(model)
		grant.Email = user.Email
		grants = append(grants, grant)
	}
	return grants, nil
}

// EndGrant withdraws a grant of a tenant, at once. Another tenant's is
// ErrNotFound, like one nobody made.
func (store *GORMOAuthStore) EndGrant(ctx context.Context, tenant TenantScope, id string) error {
	if err := tenant.validate(); err != nil {
		return err
	}
	ended := store.db.WithContext(ctx).Model(&oauthGrantModel{}).
		Where("tenant_id = ? AND id = ? AND revoked_at IS NULL", tenant.ID, id).Update("revoked_at", store.now())
	if ended.Error != nil {
		return fmt.Errorf("disconnect an app: %w", ended.Error)
	}
	if ended.RowsAffected == 0 {
		return ErrNotFound
	}
	return nil
}

// Prune deletes what has run out: requests nobody answered, tokens, grants a
// while after their end, and apps nobody let in or that have had no access for
// long. An app that has it is kept however long ago it was let in: without its
// registration it could not ask again.
func (store *GORMOAuthStore) Prune(ctx context.Context) (int64, error) {
	now := store.now()
	ended := now.Add(-endedOAuthGrantLife)
	var total int64
	for _, step := range []struct {
		model any
		match string
		at    []any
	}{
		{&oauthRequestModel{}, "expires_at <= ?", []any{now}},
		{&oauthTokenModel{}, "expires_at <= ?", []any{now}},
		{&oauthGrantModel{}, "expires_at <= ? OR revoked_at <= ?", []any{ended, ended}},
		{&oauthClientModel{}, "(approved_at IS NULL AND created_at <= ?) OR (approved_at <= ? AND id NOT IN (?))",
			[]any{now.Add(-unapprovedOAuthClientLife), now.Add(-idleOAuthClientLife), connectedClients(store.db.WithContext(ctx), now)}},
	} {
		deleted := store.db.WithContext(ctx).Where(step.match, step.at...).Delete(step.model)
		if deleted.Error != nil {
			return total, fmt.Errorf("prune apps: %w", deleted.Error)
		}
		total += deleted.RowsAffected
	}
	return total, nil
}

func grantFromModel(model oauthGrantModel) OAuthGrant {
	return OAuthGrant{
		ID: model.ID, TenantID: model.TenantID, UserID: model.UserID, UserVersion: model.UserVersion,
		ClientID: model.ClientID, ClientName: model.ClientName, RedirectURI: model.RedirectURI,
		Resource: model.Resource, Scopes: parseScopes(model.Scopes),
		CodeHash: model.CodeHash, Challenge: model.Challenge, CodeExpiresAt: model.CodeExpiresAt, CodeUsedAt: model.CodeUsedAt,
		Generation: model.Generation, RotatedAt: model.RotatedAt,
		CreatedAt: model.CreatedAt, LastUsedAt: model.LastUsedAt, ExpiresAt: model.ExpiresAt, RevokedAt: model.RevokedAt,
	}
}

func oauthReadProblem(err error, doing string) error {
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return ErrNotFound
	}
	return fmt.Errorf("%s: %w: %w", doing, ErrUnavailable, err)
}
