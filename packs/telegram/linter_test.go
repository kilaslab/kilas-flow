package telegram_test

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/nodepack"
)

// The third-party linter's verdict on this pack, kept honest: the shipped
// manifest (the file go:embed reads) fails `kilasflow pack validate` for one
// reason only, its native send and wait, which only a pack built into the
// server may declare. Any other issue is a real defect in the pack, and this
// test is what stops one hiding behind the expected refusal.
func TestTheLinterRefusesOnlyTheNativeOperation(t *testing.T) {
	t.Parallel()
	manifest, err := os.ReadFile("pack.json")
	if err != nil {
		t.Fatal(err)
	}
	var decoded struct {
		Resources []struct {
			Name       string `json:"name"`
			Operations []struct {
				Name   string `json:"name"`
				Native bool   `json:"native"`
			} `json:"operations"`
		} `json:"resources"`
	}
	if err := json.Unmarshal(manifest, &decoded); err != nil {
		t.Fatal(err)
	}
	var native []string
	for i, resource := range decoded.Resources {
		for j, operation := range resource.Operations {
			if operation.Native {
				native = append(native, fmt.Sprintf("resources[%d].operations[%d].native", i, j))
				if resource.Name != "message" || operation.Name != "sendAndWait" {
					t.Errorf("native operation %s/%s, want message/sendAndWait alone", resource.Name, operation.Name)
				}
			}
		}
	}
	if len(native) != 1 {
		t.Fatalf("native operations at %v, want exactly one", native)
	}
	issues := nodepack.ValidateBytes(manifest, "pack.json")
	if len(issues) != 1 {
		t.Fatalf("ValidateBytes() = %d issues %#v, want exactly the native operation's", len(issues), issues)
	}
	if !strings.HasSuffix(issues[0].Path, native[0]) || !strings.Contains(issues[0].Message, "native") {
		t.Errorf("issue = %#v, want it at %s", issues[0], native[0])
	}
}
