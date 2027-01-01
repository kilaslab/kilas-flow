package guardrails_test

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/migrations"
)

// upgradesPage is where an operator reads what an upgrade does to the database.
const upgradesPage = "docs/src/content/docs/operate/upgrades.md"

// lastMigrationOf010 is the last migration v0.1.0 shipped with. It never
// changes: every migration after it reaches somebody through an upgrade.
const lastMigrationOf010 = 38

var (
	migrationFile = regexp.MustCompile(`^(\d{6})_\w+\.up\.sql$`)
	migrationRow  = regexp.MustCompile("(?m)^\\| `(\\d{6}_\\w+)` \\| \\S")
	schemaVersion = regexp.MustCompile(`database is at schema version (\d+) but this build of kilasflow knows\s+migrations only up to (\d+)`)
)

// The upgrades page lists each migration an upgrade from 0.1.0 applies, with
// what it does. A migration merged without its row leaves an operator reading a
// page that says less happens to their database than does; the page once stopped
// two migrations short that way.
func TestTheUpgradesPageListsEveryMigrationSince010(t *testing.T) {
	shipped := map[string]bool{}
	for _, dialect := range []string{"sqlite", "postgres"} {
		entries, err := fs.ReadDir(migrations.FS, dialect)
		if err != nil {
			t.Fatal(err)
		}
		for _, entry := range entries {
			match := migrationFile.FindStringSubmatch(entry.Name())
			if match == nil {
				continue
			}
			if number, _ := strconv.Atoi(match[1]); number > lastMigrationOf010 {
				shipped[strings.TrimSuffix(entry.Name(), ".up.sql")] = true
			}
		}
	}
	if len(shipped) == 0 {
		t.Fatal("found no migration after 0.1.0, so this test compares nothing")
	}

	source, err := os.ReadFile(filepath.Join(repoRoot(t), filepath.FromSlash(upgradesPage)))
	if err != nil {
		t.Fatal(err)
	}
	page := string(source)

	listed := map[string]bool{}
	for _, row := range migrationRow.FindAllStringSubmatch(page, -1) {
		listed[row[1]] = true
	}
	for name := range shipped {
		if !listed[name] {
			t.Errorf("%s has no row for migration %s: add one that says what it does, under the release that ships it", upgradesPage, name)
		}
	}
	for name := range listed {
		if !shipped[name] {
			t.Errorf("%s has a row for %s, which is not a migration in migrations/", upgradesPage, name)
		}
	}

	// The error a 0.1.0 binary gives on a migrated database is quoted with a
	// version of 0.2.0. Not with the last one: each change with a migration
	// would then change the same line.
	_, section, found := strings.Cut(page, "## Upgrading from 0.1.0 to 0.2.0\n")
	if !found {
		t.Fatalf("%s has no \"Upgrading from 0.1.0 to 0.2.0\" section", upgradesPage)
	}
	section, _, _ = strings.Cut(section, "\n## ")
	var numbers []int
	for _, row := range migrationRow.FindAllStringSubmatch(section, -1) {
		number, _ := strconv.Atoi(row[1][:6])
		numbers = append(numbers, number)
	}
	quoted := schemaVersion.FindStringSubmatch(section)
	if quoted == nil || len(numbers) == 0 {
		t.Fatalf("%s: the 0.2.0 section must quote the schema-version error and list its migrations", upgradesPage)
	}
	if number, _ := strconv.Atoi(quoted[1]); !slices.Contains(numbers, number) {
		t.Errorf("%s quotes schema version %s, which is no migration it lists for 0.2.0", upgradesPage, quoted[1])
	}
	if want := strconv.Itoa(lastMigrationOf010); quoted[2] != want {
		t.Errorf("%s says 0.1.0 knows migrations up to %s, want %s", upgradesPage, quoted[2], want)
	}
}
