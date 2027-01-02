// Command audit checks how far past the start of its memory the interpreter can
// read or write, whatever the script in it does.
//
// The interpreter is CPython compiled to WebAssembly and then to Go, and its memory
// is one block. internal/snapshot.go puts that block at the start of a reservation
// that holds every address this command finds, so an access that goes wrong stops the
// script and touches nothing else. Run it after every update of pythonwasm2go:
//
//	cd third_party/go-python && go run ./audit
package main

import (
	"fmt"
	"os"
	"os/exec"
	"strings"

	"github.com/goccy/go-python/internal"
)

func main() {
	out, err := exec.Command("go", "list", "-m", "-f", "{{.Dir}}", "github.com/goccy/pythonwasm2go").Output()
	if err != nil {
		fmt.Fprintln(os.Stderr, "finding the generated code:", err)
		os.Exit(1)
	}
	root, failed := strings.TrimSpace(string(out)), false
	for _, half := range []struct {
		name string
		read func(string) (int64, []string)
	}{{"Go", pure}, {"arm64 assembly", assembly}} {
		furthest, problems := half.read(root)
		fmt.Printf("%s: the furthest byte is %d, %d past 4 GiB; the reservation holds %d\n", half.name, furthest, furthest-1<<32, uint64(internal.Reach))
		if furthest > internal.Reach {
			problems = append(problems, "the reservation is too small")
		}
		for _, problem := range problems {
			fmt.Println(problem)
			failed = true
		}
	}
	if failed {
		os.Exit(1)
	}
	fmt.Println("every access stays inside the reservation")
}
