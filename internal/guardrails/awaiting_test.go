package guardrails_test

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// keepTheirPlace are the steps that send a request with client.Do although their run has
// a place among the few that work at once.
var keepTheirPlace = map[string]string{
	"nodes/sidecar_egress.go": "the script's process waits with it, and other runs wait for one",
}

var sendsRequest = regexp.MustCompile(`\w*[cC]lient\.Do\(\w+\)`)

// A step that waits for a service gives its place to other runs meanwhile, or one slow
// service holds up every workflow. So it sends its request with awaiting.Do.
func TestStepsLeaveTheirPlaceWhileAServiceAnswers(t *testing.T) {
	root := filepath.Join("..", "..")
	for _, folder := range []string{"nodes", "internal/routing", "internal/toomany", "internal/ai"} {
		err := filepath.WalkDir(filepath.Join(root, folder), func(path string, entry fs.DirEntry, err error) error {
			if err != nil || entry.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return err
			}
			name, err := filepath.Rel(root, path)
			if err != nil || keepTheirPlace[filepath.ToSlash(name)] != "" {
				return err
			}
			source, err := os.ReadFile(path)
			for _, call := range sendsRequest.FindAllString(string(source), -1) {
				t.Errorf("%s: %s keeps the run's place while it waits; use awaiting.Do, or say in keepTheirPlace why not", name, call)
			}
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}
