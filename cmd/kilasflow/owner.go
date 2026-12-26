package main

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"strings"

	"golang.org/x/term"

	"github.com/kilaslab/kilas-flow/internal/api"
	"github.com/kilaslab/kilas-flow/internal/auth"
	"github.com/kilaslab/kilas-flow/internal/config"
	"github.com/kilaslab/kilas-flow/internal/credentials"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/signin"
)

// sessionKeyInfo is the HKDF purpose the session signing key is derived from
// the credential master key under. The key that seals secrets never signs
// anything a browser holds.
const sessionKeyInfo = "kilasflow/session-signing/v1"

// minOwnerPassword is what the setup page asks for as well.
const minOwnerPassword = 8

// masterKeys is what this process makes of the credential master key.
type masterKeys struct {
	cipher     *credentials.Cipher
	oauthState []byte
	sessions   []byte
}

// sessionSigningKey finds the key that signs browser sessions: the operator's
// own, else one derived from the credential master key, else one made up once
// and kept in the database.
//
// A derived key is preferred to a stored one because it is not in the
// database: whoever reads a dump of a server with an encryption key learns no
// way to sign a session. A server without one has only its database to keep a
// key in, and holds no credentials either.
func sessionSigningKey(ctx context.Context, cfg config.Auth, derived []byte, store *repository.GORMAuthStore, log *slog.Logger) ([]byte, error) {
	key, err := signingKeyFromEnvironment(cfg.SigningKeyEnv, log)
	if !errors.Is(err, credentials.ErrNoKey) {
		return key, err
	}
	if len(derived) > 0 {
		return derived, nil
	}
	random := make([]byte, 32)
	if _, err := rand.Read(random); err != nil {
		return nil, fmt.Errorf("make a signing key: %w", err)
	}
	stored, err := store.EnsureSessionKey(ctx, base64.StdEncoding.EncodeToString(random))
	if err != nil {
		return nil, err
	}
	key, err = base64.StdEncoding.DecodeString(stored)
	if err != nil {
		return nil, fmt.Errorf("read the stored signing key: %w", err)
	}
	return key, nil
}

// bootstrapIdentity gives an installation its first tenant and what the
// settings provide for: the operator key, and an owner for a server nobody
// opens in a browser.
//
// The tenant is ensured on every boot because the rest of the system writes
// rows against it whether or not anybody signs in, and a foreign key needs it
// to exist. The account is created only when there are no accounts at all: a
// deployment that already has users must not gain another owner because an
// environment variable outlived the first boot.
func bootstrapIdentity(ctx context.Context, cfg config.Auth, store *repository.GORMAuthStore, log *slog.Logger) error {
	tenantID := cfg.BootstrapTenant
	if tenantID == "" {
		tenantID = repository.DefaultTenantID
	}
	if _, err := store.EnsureTenant(ctx, tenantID, tenantID); err != nil {
		return fmt.Errorf("bootstrap the first tenant: %w", err)
	}

	// The operator tenant is a tenant like any other, so it needs a row before
	// a key can reference it. It is ensured on every boot for the same reason
	// the bootstrap tenant is, and migration 59 tells a used database from a
	// new one by it.
	if _, err := store.EnsureTenant(ctx, repository.OperatorTenantID, "operator"); err != nil {
		return fmt.Errorf("bootstrap the operator tenant: %w", err)
	}
	// Registered, not minted: the value is in the environment already, and an
	// operator restarting the process must keep the key they wrote down.
	// Absent, nothing is registered and the admin surface simply has no
	// credential — which is the correct state for every installation that does
	// not provision customers through the API.
	operatorKey := strings.TrimSpace(os.Getenv(cfg.OperatorKeyEnv))
	if operatorKey != "" {
		if _, err := store.EnsureAPIKey(ctx, repository.TenantScope{ID: repository.OperatorTenantID}, "operator", operatorKey); err != nil {
			return fmt.Errorf("register the operator key: %w", err)
		}
		log.Info("registered the operator API key", "tenant", repository.OperatorTenantID)
	}

	if err := bootstrapAccount(ctx, cfg, tenantID, store, log); err != nil {
		return fmt.Errorf("bootstrap the first account: %w", err)
	}
	return settleSignIn(ctx, cfg, operatorKey != "", store)
}

// bootstrapAccount creates the account the settings name, on a server without
// any.
func bootstrapAccount(ctx context.Context, cfg config.Auth, tenantID string, store *repository.GORMAuthStore, log *slog.Logger) error {
	email := strings.TrimSpace(cfg.BootstrapEmail)
	if email == "" {
		return nil
	}
	existing, err := store.CountUsers(ctx)
	if err != nil {
		return err
	}
	if existing > 0 {
		return nil
	}

	password := os.Getenv(cfg.BootstrapPasswordEnv)
	if password == "" {
		log.Warn("auth.bootstrap_email is set but the password variable is empty; no account was created",
			"variable", cfg.BootstrapPasswordEnv)
		return nil
	}
	// Held to what the setup page and -create-owner ask. As with no password, the
	// server starts without the account rather than not at all: it asks for its
	// owner in the log, and the settings can be put right and tried again.
	if !isAddress(email) {
		log.Warn("auth.bootstrap_email is not an email address; no account was created", "email", email)
		return nil
	}
	if len([]rune(password)) < minOwnerPassword {
		log.Warn(fmt.Sprintf("the first account's password needs at least %d characters; no account was created", minOwnerPassword),
			"variable", cfg.BootstrapPasswordEnv)
		return nil
	}
	hash, err := auth.HashPassword(password)
	if err != nil {
		return err
	}
	state, err := store.ReadInstallation(ctx)
	if err != nil {
		return err
	}
	// A server that ran without a sign-in before it had these settings goes on
	// as it was, account or no account: only auth.enabled or its owner turns
	// sign-in on there.
	signInRequired := cfg.Enabled == config.AuthOn || state.SignIn != repository.SignInOpen
	user, err := store.CreateFirstAccount(ctx, repository.NewOwner{
		Tenant: repository.TenantScope{ID: tenantID}, Email: email, PasswordHash: hash,
	}, signInRequired)
	if errors.Is(err, repository.ErrOwnerExists) {
		// Another server started at the same moment and was first.
		return nil
	}
	if err != nil {
		return err
	}
	log.Info("created the first account", "email", user.Email, "tenant", tenantID)
	return nil
}

// settleSignIn records that a server has whoever holds its accounts, where the
// settings or the accounts say so and the setup page has not.
//
// With sign-in switched off it records that the server is in use, so that it is
// not offered as a new one, code and all, when the setting goes. A server with an
// owner records it too: what is made in that time is not known to be the owner's.
// Nor is what a database holds from before there was this record.
//
// With auth.enabled=true and an account or an operator key, the server is
// somebody's, and stays so if the setting is ever lost: an .env that goes
// missing must not open it, nor offer its owner account to a visitor. A new
// server that has gained an account some other way is no longer new. An open one
// whose keys have signed requests in has asked for a sign-in since migration 59
// looked, so it is held to the same rule as there.
func settleSignIn(ctx context.Context, cfg config.Auth, operatorKey bool, store *repository.GORMAuthStore) error {
	if cfg.Enabled == config.AuthOff {
		return store.MarkUsed(ctx)
	}
	state, err := store.ReadInstallation(ctx)
	if err != nil {
		return err
	}
	if state.SignIn == repository.SignInRequired {
		if older, err := store.OlderThanSignIn(ctx); err != nil || !older || state.Used {
			return err
		}
		return store.MarkUsed(ctx)
	}
	accounts, err := store.CountUsers(ctx)
	if err != nil {
		return err
	}
	settled := cfg.Enabled == config.AuthOn && (accounts > 0 || operatorKey) ||
		state.SignIn == repository.SignInSetup && accounts > 0
	// Only where no setting closes the server: with one, the page that creates
	// its owner stays.
	if !settled && cfg.Enabled == config.AuthAuto && state.SignIn == repository.SignInOpen {
		if settled, err = store.HasUsedKey(ctx); err != nil {
			return err
		}
	}
	if !settled {
		return nil
	}
	return store.RequireSignIn(ctx)
}

// announceSignIn says in the log what a visitor will meet: why there is a
// sign-in when no setting asks for it, a link to create the owner when there is
// none, and a warning when it asks nobody to sign in.
func announceSignIn(ctx context.Context, cfg config.Config, signIn *signin.Gate, store *repository.GORMAuthStore, out io.Writer, log *slog.Logger) error {
	state, claimable, err := signIn.Claimable(ctx)
	if err != nil {
		return err
	}
	if !claimable {
		if !signIn.On(ctx) {
			log.Warn("the API is unauthenticated: anyone who can reach this port owns the installation",
				"because", "auth.enabled is false", "env", "KILASFLOW_AUTH_ENABLED")
			return nil
		}
		// An owner who left no setting behind may wonder where the page comes
		// from; a server without accounts has a page that lets nobody in.
		accounts, err := store.CountUsers(ctx)
		if err != nil {
			return err
		}
		if accounts == 0 {
			log.Info("this server asks for a sign-in and has no accounts",
				"create_one", "kilasflow -create-owner EMAIL", "without_sign_in", "KILASFLOW_AUTH_ENABLED=false")
		} else if cfg.Auth.Enabled == config.AuthAuto {
			log.Info("this server asks for a sign-in, because it has accounts",
				"lost_password", "kilasflow -reset-password EMAIL", "without_sign_in", "KILASFLOW_AUTH_ENABLED=false")
		}
		return nil
	}

	code, err := signin.NewCode()
	if err != nil {
		return err
	}
	if code, err = store.EnsureSetupCode(ctx, code); err != nil {
		return err
	}
	signIn.Forget()
	if code == "" {
		// Its owner was created between the two reads.
		return nil
	}
	link := api.SetupURL(cfg.Server, code)
	message := "this server has no owner yet: open the link to create the owner account"
	if state.SignIn == repository.SignInOpen && cfg.Auth.Enabled != config.AuthOn {
		message = "this server asks nobody to sign in: anyone who can reach this port owns it. Open the link to create the owner account, which turns sign-in on"
	}
	if strings.EqualFold(cfg.Log.Format, "json") {
		log.Warn(message, "open", link)
		return nil
	}
	// For a person at a terminal, on lines of its own: among the others it is
	// the one that has to be found and clicked.
	log.Warn(message)
	_, err = fmt.Fprintf(out, "\n    Create the owner account:  %s\n\n", link)
	return err
}

// createOwnerAccount is the -create-owner pass, for a server without a
// browser. Whoever can start this binary against the database is its operator,
// so it asks for no code.
func createOwnerAccount(ctx context.Context, cfg config.Auth, store *repository.GORMAuthStore, email string, in *os.File, out io.Writer) error {
	email = repository.NormalizeEmail(email)
	if !isAddress(email) {
		return fmt.Errorf("-create-owner takes an email address, not %q", email)
	}
	hash, err := readNewPassword(in, out)
	if err != nil {
		return err
	}
	tenantID := cfg.BootstrapTenant
	state, err := store.ReadInstallation(ctx)
	if err != nil {
		return err
	}
	// As on the setup page: what is in a server that ran without a sign-in is
	// the default tenant's.
	if tenantID == "" || state.InUse() {
		tenantID = repository.DefaultTenantID
	}
	if _, err := store.EnsureTenant(ctx, tenantID, tenantID); err != nil {
		return err
	}
	owner := repository.NewOwner{Tenant: repository.TenantScope{ID: tenantID}, Email: email, PasswordHash: hash}
	user, err := store.CreateFirstAccount(ctx, owner, true)
	if errors.Is(err, repository.ErrOwnerExists) && state.SignIn != repository.SignInRequired {
		user, err = store.ClaimServer(ctx, owner)
	}
	switch {
	case errors.Is(err, repository.ErrOwnerExists):
		return errors.New("this server already has accounts, so it has an owner: use -reset-password to give one of them a new password, or the operator key to create another")
	case errors.Is(err, repository.ErrAlreadyExists):
		return fmt.Errorf("this server already has an account with the address %s: open the setup link from its log and use that account's password, or name another address", email)
	case err != nil:
		return err
	}
	_, _ = fmt.Fprintf(out, "Created the owner account %s. The server asks for a sign-in from now on.\n", user.Email)
	if cfg.Enabled == config.AuthOff {
		_, _ = fmt.Fprintln(out, "auth.enabled is false, so it does not yet: remove that setting and restart it.")
	}
	return nil
}

// isAddress is the setup page's rule for the address an owner signs in with.
func isAddress(email string) bool {
	name, host, found := strings.Cut(email, "@")
	return found && name != "" && host != "" && !strings.ContainsAny(host, "@") && !strings.ContainsAny(email, " \t\r\n")
}

// resetAccountPassword is the -reset-password pass, the way back in for an
// owner who lost the password. Every session of the account ends with it.
func resetAccountPassword(ctx context.Context, store *repository.GORMAuthStore, email string, in *os.File, out io.Writer) error {
	user, err := store.FindUserForLogin(ctx, email)
	if errors.Is(err, repository.ErrNotFound) {
		return fmt.Errorf("this server has no account with the address %s", repository.NormalizeEmail(email))
	}
	if err != nil {
		return err
	}
	hash, err := readNewPassword(in, out)
	if err != nil {
		return err
	}
	if _, err := store.SetUserPassword(ctx, repository.TenantScope{ID: user.TenantID}, user.ID, hash); err != nil {
		return err
	}
	_, _ = fmt.Fprintf(out, "%s has a new password.\n", user.Email)
	if user.DisabledAt != nil {
		_, _ = fmt.Fprintf(out, "The account is disabled, so it still cannot sign in. The operator key enables it: POST /api/v1/tenants/%s/users/%s/enable\n", user.TenantID, user.ID)
	}
	return nil
}

// readNewPassword reads a password and returns its hash. At a terminal it asks
// for it without showing it; otherwise it takes the first line, so a password
// never has to be an argument other users of the computer can see.
func readNewPassword(in *os.File, out io.Writer) (string, error) {
	var password string
	if term.IsTerminal(int(in.Fd())) {
		_, _ = fmt.Fprintf(out, "New password (at least %d characters): ", minOwnerPassword)
		typed, err := term.ReadPassword(int(in.Fd()))
		_, _ = fmt.Fprintln(out)
		if err != nil {
			return "", fmt.Errorf("read the password: %w", err)
		}
		password = string(typed)
	} else {
		line, err := bufio.NewReader(in).ReadString('\n')
		if err != nil && !errors.Is(err, io.EOF) {
			return "", fmt.Errorf("read the password: %w", err)
		}
		password = strings.TrimRight(line, "\r\n")
	}
	if len([]rune(password)) < minOwnerPassword {
		return "", fmt.Errorf("the password needs at least %d characters; nothing was changed", minOwnerPassword)
	}
	return auth.HashPassword(password)
}
