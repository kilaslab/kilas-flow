package repository

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/schema"

	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// SignInState is what the database says about signing in to this server. It
// decides only where auth.enabled leaves the question open; internal/signin
// puts the two together.
type SignInState string

const (
	// SignInSetup is a new server: it has no owner and answers nobody.
	SignInSetup SignInState = "setup"
	// SignInOpen is a server that was already in use without a sign-in when
	// this state was introduced. It goes on as it was until it gets an owner.
	SignInOpen SignInState = "open"
	// SignInRequired is a server with an owner. Nothing leads back from it.
	SignInRequired SignInState = "required"
)

// Installation is the one row about the server as a whole.
type Installation struct {
	SignIn SignInState
	// SetupCode is the one-time code that lets its holder create the owner.
	// Empty until a server asks for one, and again once there is an owner. It
	// is stored readable because every replica prints it, and because whoever
	// can read this table before there is an owner has the server anyway.
	SetupCode string
	// Used says that this server has run without a sign-in, so there may be
	// something on it that is not its owner's. Nothing leads back from it.
	Used bool
	// CreatedAt is when this database first held a server.
	CreatedAt time.Time
	// DefaultsVersion says which of the server's defaults this database was made
	// with. 0 is one that was in use before a default changed what becomes of the
	// operator's data or who is let in, and it goes on as it was.
	DefaultsVersion int
}

// InUse says whether there may be anything on a server that has no owner yet.
// What there is belongs to the default tenant: without a sign-in every request
// does.
func (installation Installation) InUse() bool {
	return installation.Used || installation.SignIn == SignInOpen
}

// ErrOwnerExists says the owner account was not created because this server
// already has one.
var ErrOwnerExists = errors.New("this server already has an owner")

// installationModel is the row migration 59 writes. ID is always 1.
type installationModel struct {
	ID         int64  `gorm:"primaryKey"`
	SignIn     string `gorm:"not null;size:16"`
	SetupCode  string `gorm:"not null;size:64;default:''"`
	SessionKey string `gorm:"not null;size:64;default:''"`
	Used       bool   `gorm:"not null;default:false"`
	CreatedAt  time.Time
	UpdatedAt  time.Time
	// DefaultsVersion is written by the migrations alone.
	DefaultsVersion int `gorm:"not null;default:0"`
}

func (installationModel) TableName(namer schema.Namer) string {
	return namer.TableName("installations")
}

const installationID = 1

// ReadInstallation reads the server's state.
func (store *GORMAuthStore) ReadInstallation(ctx context.Context) (Installation, error) {
	model, err := store.readInstallation(ctx)
	if err != nil {
		return Installation{}, err
	}
	return Installation{
		SignIn: SignInState(model.SignIn), SetupCode: model.SetupCode, Used: model.Used, CreatedAt: model.CreatedAt,
		DefaultsVersion: model.DefaultsVersion,
	}, nil
}

func (store *GORMAuthStore) readInstallation(ctx context.Context) (installationModel, error) {
	var model installationModel
	if err := store.db.WithContext(ctx).Where("id = ?", installationID).Take(&model).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return installationModel{}, fmt.Errorf("the installations table has lost the one row that says whether this server asks for a sign-in; "+
				"restore it from a backup, or put back one that asks: INSERT INTO installations (id, sign_in, created_at, updated_at) "+
				"VALUES (1, 'required', CURRENT_TIMESTAMP, CURRENT_TIMESTAMP), with database.table_prefix before the name if it is set: %w", ErrNotFound)
		}
		return installationModel{}, fmt.Errorf("read the installation: %w: %w", ErrUnavailable, err)
	}
	return model, nil
}

// EnsureSetupCode stores a setup code unless one is there already, and returns
// the one that is. Servers that start together end up with the same code, and
// a restart keeps it, so a link copied from an earlier log still works. A
// server with an owner stores none and returns none.
func (store *GORMAuthStore) EnsureSetupCode(ctx context.Context, code string) (string, error) {
	if err := store.db.WithContext(ctx).Model(&installationModel{}).
		Where("id = ? AND setup_code = '' AND sign_in <> ?", installationID, string(SignInRequired)).
		Updates(map[string]any{"setup_code": code, "updated_at": store.now()}).Error; err != nil {
		return "", fmt.Errorf("store the setup code: %w", err)
	}
	model, err := store.readInstallation(ctx)
	return model.SetupCode, err
}

// EnsureSessionKey stores a session signing key unless one is there already,
// and returns the one that is, so every replica signs with the same one.
func (store *GORMAuthStore) EnsureSessionKey(ctx context.Context, key string) (string, error) {
	if err := store.db.WithContext(ctx).Model(&installationModel{}).
		Where("id = ? AND session_key = ''", installationID).
		Updates(map[string]any{"session_key": key, "updated_at": store.now()}).Error; err != nil {
		return "", fmt.Errorf("store the session signing key: %w", err)
	}
	model, err := store.readInstallation(ctx)
	return model.SessionKey, err
}

// MarkUsed records that a server has run with sign-in switched off.
func (store *GORMAuthStore) MarkUsed(ctx context.Context) error {
	if err := store.db.WithContext(ctx).Model(&installationModel{}).Where("id = ? AND NOT used", installationID).
		Updates(map[string]any{"used": true, "updated_at": store.now()}).Error; err != nil {
		return fmt.Errorf("record that the server was used: %w", err)
	}
	return nil
}

// OlderThanSignIn says whether a server ran on this database before the
// installation was recorded. Nothing tells whether it always asked for a sign-in.
func (store *GORMAuthStore) OlderThanSignIn(ctx context.Context) (bool, error) {
	model, err := store.readInstallation(ctx)
	if err != nil {
		return false, err
	}
	// The first migrations make the default tenant, by the same clock as the
	// installation: moments before it in a new database. Whoever reached a server
	// without a sign-in worked in that tenant, so one that is gone took what they
	// made with it.
	var first tenantModel
	err = store.db.WithContext(ctx).Select("created_at").Where("id = ?", DefaultTenantID).Take(&first).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("read when the first tenant was made: %w", err)
	}
	return first.CreatedAt.Before(model.CreatedAt.Add(-time.Minute)), nil
}

// RequireSignIn records that this server has an owner, or somebody else who
// holds its accounts, so that sign-in stays on when auth.enabled is no longer
// set.
func (store *GORMAuthStore) RequireSignIn(ctx context.Context) error {
	if err := requireSignIn(store.db.WithContext(ctx), store.now()).Error; err != nil {
		return fmt.Errorf("record that sign-in is required: %w", err)
	}
	return nil
}

// HasUsedKey says whether an API key has ever signed a request in. That is
// written down only where a request had to authenticate, so it shows that this
// server has asked for a sign-in.
func (store *GORMAuthStore) HasUsedKey(ctx context.Context) (bool, error) {
	var used int64
	if err := store.db.WithContext(ctx).Model(&apiKeyModel{}).Where("last_used_at IS NOT NULL").Limit(1).Count(&used).Error; err != nil {
		return false, fmt.Errorf("look for a used API key: %w", err)
	}
	return used > 0, nil
}

// requireSignIn moves the row to its last state. RowsAffected is 0 when it was
// there already, which is how one of two racing callers learns it lost: the
// second UPDATE waits for the first one's row and then no longer matches it.
func requireSignIn(tx *gorm.DB, now time.Time) *gorm.DB {
	return tx.Model(&installationModel{}).
		Where("id = ? AND sign_in <> ?", installationID, string(SignInRequired)).
		Updates(map[string]any{
			"sign_in": string(SignInRequired), "setup_code": "", "updated_at": now,
			// An open server was in use, and is no longer told by its state.
			"used": gorm.Expr("CASE WHEN sign_in = ? THEN ? ELSE used END", string(SignInOpen), true),
		})
}

// NewOwner is the account a server is claimed with.
type NewOwner struct {
	Tenant       TenantScope
	Email        string
	Name         string
	PasswordHash string
}

// ClaimServer creates the owner account and turns sign-in on, in one
// transaction and exactly once: of two requests that arrive together one gets
// the account and the other ErrOwnerExists. A crash in between leaves neither.
func (store *GORMAuthStore) ClaimServer(ctx context.Context, owner NewOwner) (User, error) {
	return store.createOwner(ctx, owner, func(tx *gorm.DB) error {
		claimed := requireSignIn(tx, store.now())
		if claimed.Error != nil {
			return fmt.Errorf("claim the server: %w", claimed.Error)
		}
		if claimed.RowsAffected == 0 {
			return ErrOwnerExists
		}
		return nil
	})
}

// ClaimServerAs turns sign-in on for an account that exists already, on a
// server that has accounts and still runs without a sign-in.
func (store *GORMAuthStore) ClaimServerAs(ctx context.Context, tenant TenantScope, userID string) error {
	return store.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		claimed := requireSignIn(tx, store.now())
		if claimed.Error != nil {
			return fmt.Errorf("claim the server: %w", claimed.Error)
		}
		if claimed.RowsAffected == 0 {
			return ErrOwnerExists
		}
		var usable int64
		if err := tx.Model(&userModel{}).
			Where("tenant_id = ? AND id = ? AND disabled_at IS NULL", tenant.ID, userID).
			Count(&usable).Error; err != nil {
			return fmt.Errorf("read the account: %w", err)
		}
		if usable != 1 {
			return ErrNotFound
		}
		return nil
	})
}

// CreateFirstAccount creates an account on a server that has none, for the
// ways in that need no browser: the bootstrap settings and -create-owner. With
// requireSignIn it also turns sign-in on. A server with an account answers
// ErrOwnerExists.
func (store *GORMAuthStore) CreateFirstAccount(ctx context.Context, owner NewOwner, signInRequired bool) (User, error) {
	return store.createOwner(ctx, owner, func(tx *gorm.DB) error {
		// Written before the count is read, and always: the row's lock is what
		// makes a second starter wait and then count the first one's account.
		if err := tx.Model(&installationModel{}).Where("id = ?", installationID).
			Update("updated_at", store.now()).Error; err != nil {
			return fmt.Errorf("claim the server: %w", err)
		}
		var accounts int64
		if err := tx.Model(&userModel{}).Count(&accounts).Error; err != nil {
			return fmt.Errorf("count users: %w", err)
		}
		if accounts > 0 {
			return ErrOwnerExists
		}
		if !signInRequired {
			return nil
		}
		return requireSignIn(tx, store.now()).Error
	})
}

func (store *GORMAuthStore) createOwner(ctx context.Context, owner NewOwner, claim func(tx *gorm.DB) error) (User, error) {
	email := NormalizeEmail(owner.Email)
	if owner.Tenant.ID == "" || email == "" || owner.PasswordHash == "" {
		return User{}, fmt.Errorf("an owner needs a tenant, an email address and a password")
	}
	id, err := workflow.NewID("usr")
	if err != nil {
		return User{}, err
	}
	now := store.now()
	model := userModel{
		ID: id, TenantID: owner.Tenant.ID, Email: email, PasswordHash: owner.PasswordHash,
		Name: strings.TrimSpace(owner.Name), CreatedAt: now, UpdatedAt: now,
	}
	err = store.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := claim(tx); err != nil {
			return err
		}
		if err := tx.Omit("Tenant").Create(&model).Error; err != nil {
			if errors.Is(err, gorm.ErrDuplicatedKey) {
				return fmt.Errorf("%w: account %q", ErrAlreadyExists, email)
			}
			return fmt.Errorf("create the owner: %w", err)
		}
		return nil
	})
	if err != nil {
		return User{}, err
	}
	return userFromModel(model, false), nil
}
