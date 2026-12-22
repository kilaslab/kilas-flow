package nodes_test

import (
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"
)

func passwordCheck(t *testing.T, password, hash string) any {
	t.Helper()
	return runCrypto(t, map[string]any{"action": "verifyPassword", "password": password, "passwordHash": hash, "dataPropertyName": "ok"})[0].JSON["ok"]
}

func TestAPasswordHashIsSaltedAndChecksOut(t *testing.T) {
	t.Parallel()
	hash := func() string {
		return runCrypto(t, map[string]any{"action": "hashPassword", "password": "correct horse"})[0].JSON["data"].(string)
	}
	first, second := hash(), hash()
	if first == second || !strings.HasPrefix(first, "$argon2id$v=19$m=19456,t=2,p=1$") || strings.Contains(first, "correct") {
		t.Fatalf("hashes = %s and %s, want two salted Argon2id hashes", first, second)
	}
	if passwordCheck(t, "correct horse", first) != true || passwordCheck(t, "correct horse", " "+second+"\n") != true {
		t.Error("the right password was refused")
	}
	for _, wrong := range []string{"", "Correct horse", "correct horse "} {
		if passwordCheck(t, wrong, first) != false {
			t.Errorf("%q was accepted", wrong)
		}
	}
	if _, err := runCryptoErr(t, map[string]any{"action": "hashPassword", "password": ""}); err == nil {
		t.Error("an empty password was hashed")
	}
	if _, err := runCryptoErr(t, map[string]any{"action": "hashPassword", "password": strings.Repeat("x", 5000)}); err == nil {
		t.Error("an endless password was hashed")
	}
}

// Users who bring their hashes from another framework can still log in.
func TestABcryptHashChecksOut(t *testing.T) {
	t.Parallel()
	long := strings.Repeat("long password ", 6)[:72]
	for _, password := range []string{"correct horse", long} {
		hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.MinCost)
		if err != nil {
			t.Fatal(err)
		}
		// PHP writes the same hash as $2y$.
		for _, stored := range []string{string(hash), strings.Replace(string(hash), "$2a$", "$2y$", 1)} {
			if passwordCheck(t, password, stored) != true || passwordCheck(t, "wrong", stored) != false {
				t.Errorf("%s was not checked", stored)
			}
		}
	}
}

// An answer must not tell which addresses have an account.
func TestAMissingUserTakesAsLongAsAWrongPassword(t *testing.T) {
	stored := runCrypto(t, map[string]any{"action": "hashPassword", "password": "correct horse"})[0].JSON["data"].(string)
	fastest := func(hash string) time.Duration {
		best := time.Hour
		for range 5 {
			began := time.Now()
			if passwordCheck(t, "wrong", hash) != false {
				t.Fatal("a wrong password was accepted")
			}
			best = min(best, time.Since(began))
		}
		return best
	}
	missing, wrong := fastest(""), fastest(stored)
	if missing < wrong/2 || missing > wrong*2 {
		t.Errorf("a missing user took %s and a wrong password %s", missing, wrong)
	}
}

// A hash is read from a table, and says itself what it costs to check.
func TestAHashThatWouldCostTooMuchIsRefused(t *testing.T) {
	t.Parallel()
	const salt, key = "c2FsdHNhbHRzYWx0", "a2V5a2V5a2V5a2V5a2V5a2V5"
	for _, hash := range []string{
		"$argon2id$v=19$m=4194304,t=2,p=1$" + salt + "$" + key,
		"$argon2id$v=19$m=19456,t=1000000,p=1$" + salt + "$" + key,
		"$argon2id$v=19$m=131072,t=5,p=1$" + salt + "$" + key,
		"$argon2id$v=19$m=19456,t=2,p=0$" + salt + "$" + key,
		"$argon2id$v=19$m=-1,t=2,p=1$" + salt + "$" + key,
		"$argon2id$v=16$m=19456,t=2,p=1$" + salt + "$" + key,
		"$argon2id$v=19$m=19456,t=2,p=1$" + salt,
		"$argon2id$v=19$m=19456,t=2,p=1$" + salt + "$short",
		"$2a$31$abcdefghijklmnopqrstuuKk0Q8oXq0q0q0q0q0q0q0q0q0q0q0qq",
		"$2a$broken", "5f4dcc3b5aa765d61d8327deb882cf99", "correct horse",
	} {
		began := time.Now()
		if _, err := runCryptoErr(t, map[string]any{"action": "verifyPassword", "password": "correct horse", "passwordHash": hash}); err == nil {
			t.Errorf("%s was read", hash)
		}
		if time.Since(began) > 2*time.Second {
			t.Errorf("%s took %s", hash, time.Since(began))
		}
	}
}

func TestPasswordsAtOnceEachGetTheirAnswer(t *testing.T) {
	t.Parallel()
	var group sync.WaitGroup
	for index := range 12 {
		group.Go(func() {
			password := strings.Repeat("p", index+1)
			hash := runCrypto(t, map[string]any{"action": "hashPassword", "password": password})[0].JSON["data"].(string)
			if passwordCheck(t, password, hash) != true {
				t.Errorf("password %d was refused", index)
			}
		})
	}
	group.Wait()
}
