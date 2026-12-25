package nodes

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"runtime"
	"strings"
	"sync"

	"golang.org/x/crypto/argon2"
	"golang.org/x/crypto/bcrypt"
)

// The cost of one password: OWASP's recommendation for Argon2id. It is meant
// to be slow, some tens of milliseconds, which is what makes a stolen table of
// hashes expensive to guess through.
const (
	passwordMemoryKiB = 19 * 1024
	passwordPasses    = 2
	passwordThreads   = 1
	passwordSaltSize  = 16
	passwordKeySize   = 32
	// maxPasswordSize bounds the text that is hashed.
	maxPasswordSize = 4096
	// A hash read from a table says what it costs to check. These bound it, so
	// a row somebody planted cannot take the server's memory or minutes.
	// The product of memory and passes is what the time goes by: this much is
	// about a second.
	maxPasswordMemoryKiB = 128 * 1024
	maxPasswordWorkKiB   = 512 * 1024
	maxPasswordThreads   = 8
	maxBcryptCost        = 14
)

// passwordTurns lets only as many passwords be worked on at once as there are
// processors: each takes a whole one and its memory for as long as it runs. How
// many the server uses is settled as it starts, so it is asked with the first.
var passwordTurns = sync.OnceValue(func() chan struct{} { return make(chan struct{}, max(runtime.GOMAXPROCS(0), 1)) })

func passwordTurn(ctx context.Context) (func(), error) {
	turns := passwordTurns()
	select {
	case turns <- struct{}{}:
		return func() { <-turns }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// hashPassword answers password's Argon2id hash in the usual text form
// ($argon2id$v=19$m=…,t=…,p=…$salt$key), which holds all that checking it needs.
func hashPassword(ctx context.Context, password string) (string, error) {
	if password == "" {
		return "", errors.New("the password is empty")
	}
	if len(password) > maxPasswordSize {
		return "", fmt.Errorf("the password is longer than %d bytes", maxPasswordSize)
	}
	salt := make([]byte, passwordSaltSize)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	done, err := passwordTurn(ctx)
	if err != nil {
		return "", err
	}
	defer done()
	key := argon2.IDKey([]byte(password), salt, passwordPasses, passwordMemoryKiB, passwordThreads, passwordKeySize)
	text := base64.RawStdEncoding.EncodeToString
	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s", argon2.Version, passwordMemoryKiB, passwordPasses, passwordThreads, text(salt), text(key)), nil
}

// passwordMatches reports whether hash is password's. It reads Argon2id and
// bcrypt, the form most frameworks and Supabase store.
//
// An empty hash is a user that was not found. It never matches, and takes as
// long as checking a hash made here, so the time of an answer does not tell a
// caller which addresses have an account. A hash made elsewhere may cost more or
// less than that.
func passwordMatches(ctx context.Context, password, hash string) (bool, error) {
	if len(password) > maxPasswordSize {
		return false, nil
	}
	done, err := passwordTurn(ctx)
	if err != nil {
		return false, err
	}
	defer done()
	hash = strings.TrimSpace(hash)
	switch {
	case hash == "":
		argon2.IDKey([]byte(password), make([]byte, passwordSaltSize), passwordPasses, passwordMemoryKiB, passwordThreads, passwordKeySize)
		return false, nil
	case strings.HasPrefix(hash, "$argon2id$"):
		return argonMatches(password, hash)
	case strings.HasPrefix(hash, "$2a$"), strings.HasPrefix(hash, "$2b$"), strings.HasPrefix(hash, "$2y$"):
		if cost, err := bcrypt.Cost([]byte(hash)); err != nil || cost > maxBcryptCost {
			return false, fmt.Errorf("the hash is damaged, or costs more than bcrypt's %d", maxBcryptCost)
		}
		// bcrypt reads 72 bytes and the frameworks that made the hash cut
		// longer passwords there.
		return bcrypt.CompareHashAndPassword([]byte(hash), []byte(password)[:min(len(password), 72)]) == nil, nil
	default:
		return false, errors.New("the hash is neither Argon2id nor bcrypt")
	}
}

func argonMatches(password, hash string) (bool, error) {
	damaged := errors.New("the Argon2id hash is damaged, or costs more than this server spends on one")
	parts := strings.Split(hash, "$")
	if len(parts) != 6 {
		return false, damaged
	}
	var version, memory, passes, threads int
	if _, err := fmt.Sscanf(parts[2], "v=%d", &version); err != nil || version != argon2.Version {
		return false, damaged
	}
	if _, err := fmt.Sscanf(parts[3], "m=%d,t=%d,p=%d", &memory, &passes, &threads); err != nil ||
		memory < 8 || memory > maxPasswordMemoryKiB || passes < 1 || passes > maxPasswordWorkKiB/memory || threads < 1 || threads > maxPasswordThreads {
		return false, damaged
	}
	salt, saltErr := base64.RawStdEncoding.DecodeString(strings.TrimRight(parts[4], "="))
	key, keyErr := base64.RawStdEncoding.DecodeString(strings.TrimRight(parts[5], "="))
	if saltErr != nil || keyErr != nil || len(salt) < 8 || len(salt) > 64 || len(key) < 16 || len(key) > 64 {
		return false, damaged
	}
	got := argon2.IDKey([]byte(password), salt, uint32(passes), uint32(memory), uint8(threads), uint32(len(key)))
	return subtle.ConstantTimeCompare(got, key) == 1, nil
}
