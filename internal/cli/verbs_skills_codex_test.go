package cli

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Codex documents .agents/skills, in the repository and in the home directory,
// so that is where --target codex installs.
func TestSkillsInstallForCodexGoesWhereCodexReads(t *testing.T) {
	work, home := skillsTestEnv(t)
	for scope, root := range map[string]string{"project": work, "user": home} {
		code, stdout, stderr := skillsCLI(t, home, "skills", "install", "--target", "codex", "--scope", scope, "--json")
		if code != ExitOK || stderr != "" {
			t.Fatalf("%s: install = %d %s%s", scope, code, stdout, stderr)
		}
		if _, err := os.Stat(filepath.Join(root, ".agents", "skills", "using-kilasflow-skills", "SKILL.md")); err != nil {
			t.Errorf("%s: %v", scope, err)
		}
		if _, err := os.Stat(filepath.Join(root, ".codex")); !os.IsNotExist(err) {
			t.Errorf("%s: .codex exists (%v), want nothing there", scope, err)
		}
		if code, stdout, _ := skillsCLI(t, home, "skills", "check", "--target", "codex", "--scope", scope, "--json"); code != ExitOK {
			t.Errorf("%s: check = %d %s", scope, code, stdout)
		}
	}
}

// A bundle in .codex/skills, where --target codex used to install, keeps
// working: check finds it and says how to move, a stale one is reported and
// can be updated in place, and an install in the new place names the copy that
// is left, which it does not touch.
func TestSkillsInstalledForCodexInTheOldDirectory(t *testing.T) {
	work, home := skillsTestEnv(t)
	old := filepath.Join(work, ".codex", "skills")
	if code, stdout, _ := skillsCLI(t, home, "skills", "install", "--target", skillsOldCodexTarget, "--json"); code != ExitOK {
		t.Fatalf("install = %d %s", code, stdout)
	}

	code, stdout, stderr := skillsCLI(t, home, "skills", "check", "--target", "codex", "--json")
	if code != ExitOK || !strings.HasSuffix(field(t, envelopeData(t, stdout), "path"), filepath.Join(".codex", "skills")) ||
		!strings.Contains(stderr, "kilasflow skills install --target codex --scope project") {
		t.Errorf("check of the old copy = %d %s%s, want it found, with how to move", code, stdout, stderr)
	}
	srv, _ := mcpStub(t, map[string]http.HandlerFunc{"/": jsonBody(http.StatusOK, `{}`)})
	code, stdout, _ = skillsCLI(t, home, "context", "--url", srv.URL, "--json")
	if !strings.Contains(stdout, `"target":"`+skillsOldCodexTarget+`"`) || strings.Count(stdout, `"differences"`) != 1 {
		t.Errorf("context = %d %s, want the old copy once", code, stdout)
	}

	stale := filepath.Join(old, "using-kilasflow-skills", "SKILL.md")
	if err := os.WriteFile(stale, []byte("edited"), 0o600); err != nil {
		t.Fatal(err)
	}
	code, stdout, _ = skillsCLI(t, home, "skills", "check", "--target", "codex", "--json")
	message := field(t, failureObject(t, stdout), "message")
	if code != ExitFailure || !strings.Contains(message, "skills install --force --target "+skillsOldCodexTarget+" --scope project") {
		t.Errorf("check of a stale old copy = %d %q, want drift and the command that updates it", code, message)
	}

	code, stdout, stderr = skillsCLI(t, home, "skills", "install", "--target", "codex", "--json")
	if code != ExitOK || !strings.Contains(stderr, "lists each skill twice") {
		t.Errorf("install beside the old copy = %d %s%s, want a warning about it", code, stdout, stderr)
	}
	if left, err := os.ReadFile(stale); err != nil || string(left) != "edited" {
		t.Errorf("the old copy was changed: %q %v", left, err)
	}
	if code, stdout, stderr := skillsCLI(t, home, "skills", "check", "--target", "codex", "--json"); code != ExitOK ||
		!strings.HasSuffix(field(t, envelopeData(t, stdout), "path"), filepath.Join(".agents", "skills")) || !strings.Contains(stderr, "lists each skill twice") {
		t.Errorf("check with both = %d %s%s, want the new copy and the warning", code, stdout, stderr)
	}

	// A link from the old directory to the new one is one copy.
	if err := os.RemoveAll(old); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(work, ".agents", "skills"), old); err != nil {
		t.Fatal(err)
	}
	if code, stdout, stderr := skillsCLI(t, home, "skills", "check", "--target", "codex", "--json"); code != ExitOK || stderr != "" {
		t.Errorf("check through a link = %d %s%s, want no warning", code, stdout, stderr)
	}
}
