package repository_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/credentials"
	"github.com/kilaslab/kilas-flow/internal/database"
	"github.com/kilaslab/kilas-flow/internal/fielderr"
	"github.com/kilaslab/kilas-flow/internal/repository"
)

// The store caps a new name at 120 characters, counted in runes after trimming,
// on create and on a rename.
func TestTheStoreCapsANewCredentialName(t *testing.T) {
	eachDriver(t, assertNameCap)
}

func assertNameCap(t *testing.T, db *database.DB) {
	store := repository.NewCredentialStore(db.DB, stateCipher(t, 0x51))
	ctx := context.Background()
	tenant := repository.TenantScope{ID: "drv-name-cap"}
	bearer := func(name string) credentials.Record {
		return credentials.Record{Name: name, Type: "httpBearerAuth", Fields: map[string]string{"token": "t"}}
	}

	// 120 three-byte runes, padded: accepted and stored trimmed.
	multibyte := strings.Repeat("界", credentials.MaxNameLength)
	created, err := store.Create(ctx, tenant, bearer("  "+multibyte+"  "))
	if err != nil {
		t.Fatalf("Create(120 runes) error = %v", err)
	}
	if created.Name != multibyte {
		t.Fatalf("stored name = %q, want it trimmed", created.Name)
	}

	assertNameRefused(t, "Create(121 runes)", func() error {
		_, err := store.Create(ctx, tenant, bearer(strings.Repeat("a", credentials.MaxNameLength+1)))
		return err
	})
	assertNameRefused(t, "Update to 121 runes", func() error {
		_, err := store.Update(ctx, tenant, created.ID, bearer(strings.Repeat("界", credentials.MaxNameLength+1)))
		return err
	})
}

func assertNameRefused(t *testing.T, label string, write func() error) {
	t.Helper()
	err := write()
	var failure *fielderr.Error
	if !errors.As(err, &failure) || failure.Field != "name" || !strings.Contains(failure.Message, "at most 120 characters") {
		t.Fatalf("%s error = %v, want a name field error naming the 120-character limit", label, err)
	}
}

// A row saved before the cap keeps working: it lists, resolves for a run, and
// takes an update that sends its name back unchanged (an edit form, a token
// refresh). Only renaming it to another over-long name is refused.
func TestACredentialNamedBeforeTheCapKeepsWorking(t *testing.T) {
	eachDriver(t, assertLegacyNameKeepsWorking)
}

func assertLegacyNameKeepsWorking(t *testing.T, db *database.DB) {
	store := repository.NewCredentialStore(db.DB, stateCipher(t, 0x52))
	ctx := context.Background()
	tenant := repository.TenantScope{ID: "drv-name-legacy"}
	created, err := store.Create(ctx, tenant, credentials.Record{
		Name: "short", Type: "httpBearerAuth", Fields: map[string]string{"token": "old"},
	})
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	legacy := strings.Repeat("L", 200)
	if err := db.Exec("UPDATE credentials SET name = ? WHERE id = ?", legacy, created.ID).Error; err != nil {
		t.Fatalf("write the legacy name: %v", err)
	}

	if record, fields, err := store.Resolve(ctx, tenant, created.ID); err != nil || record.Name != legacy || fields["token"] != "old" {
		t.Fatalf("Resolve() = %q, %v, %v; want the legacy row whole", record.Name, fields, err)
	}
	updated, err := store.Update(ctx, tenant, created.ID, credentials.Record{
		Name: " " + legacy + " ", Fields: map[string]string{"token": "new"},
	})
	if err != nil {
		t.Fatalf("Update() keeping the legacy name error = %v", err)
	}
	if updated.Name != legacy {
		t.Fatalf("name after update = %q, want the legacy name kept", updated.Name)
	}
	if _, fields, err := store.Resolve(ctx, tenant, created.ID); err != nil || fields["token"] != "new" {
		t.Fatalf("token after update = %v, %v; want the new one", fields, err)
	}
	assertNameRefused(t, "Update to another over-long name", func() error {
		_, err := store.Update(ctx, tenant, created.ID, credentials.Record{Name: legacy + "!", Fields: map[string]string{}})
		return err
	})
	if _, err := store.Update(ctx, tenant, created.ID, credentials.Record{Name: "renamed", Fields: map[string]string{}}); err != nil {
		t.Fatalf("Update() to a short name error = %v", err)
	}
}

// A service account whose whole JSON key file was pasted is stored with the
// address the file names, which is what its spreadsheets are shared with and is
// no secret.
func TestAServiceAccountIsStoredWithTheAddressOfItsKeyFile(t *testing.T) {
	eachDriver(t, func(t *testing.T, db *database.DB) {
		store := repository.NewCredentialStore(db.DB, stateCipher(t, 0x52))
		ctx := context.Background()
		tenant := repository.TenantScope{ID: "drv-key-file"}
		file := `{"type":"service_account","private_key":"x","client_email":"sheets@example.iam.gserviceaccount.com"}`
		record := credentials.Record{Name: "Sheets", Type: credentials.GoogleServiceAccountType, Fields: map[string]string{"privateKey": file}}
		created, err := store.Create(ctx, tenant, record)
		if err != nil {
			t.Fatalf("Create(a whole key file) error = %v", err)
		}
		// An edit that clears the address reads it from the stored file again.
		updated, err := store.Update(ctx, tenant, created.ID, credentials.Record{
			Name: "Sheets", Type: credentials.GoogleServiceAccountType,
			Fields: map[string]string{"privateKey": credentials.RedactedValue, "email": ""},
		})
		if err != nil {
			t.Fatalf("Update() error = %v", err)
		}
		for when, id := range map[string]string{"created": created.ID, "updated": updated.ID} {
			stored, _, err := store.Resolve(ctx, tenant, id)
			if err != nil {
				t.Fatal(err)
			}
			if got := stored.Fields["email"]; got != "sheets@example.iam.gserviceaccount.com" {
				t.Errorf("%s: stored email = %q, want the file's", when, got)
			}
		}
	})
}
