//go:build unix

package codingagent

import (
	"os"
	"path/filepath"
	"testing"
)

// The test binary plays every process a run has. Started with a role it is the
// supervisor or the launcher, as the server's binary is; hard-linked under an
// agent's name it is that agent (see fakeagent_test.go).
func TestMain(m *testing.M) {
	if code, handled := ServeRole(); handled {
		os.Exit(code)
	}
	switch filepath.Base(os.Args[0]) {
	case "claude", "opencode":
		os.Exit(fakeAgent(filepath.Base(os.Args[0]), os.Args[1:]))
	}
	closeMemory = func() {}
	os.Exit(m.Run())
}
