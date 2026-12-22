package packinstall

import (
	"fmt"

	"github.com/kilaslab/kilas-flow/internal/nodepack"
)

// Kind is why an operation was refused, so a caller can choose an exit code
// without reading a sentence.
type Kind int

const (
	// KindFailed is an environment failure: a full disk, a missing right.
	KindFailed Kind = iota
	// KindUsage is a request that cannot mean anything: a URL for a source, a
	// name that is a path.
	KindUsage
	// KindSource is a source directory an install does not accept: a symbolic
	// link, a file over its limit, a manifest that is missing.
	KindSource
	// KindDigestRequired is a source nobody has approved a digest for.
	KindDigestRequired
	// KindDigestMismatch is a file whose bytes are not the approved ones.
	KindDigestMismatch
	// KindInvalid is a set of packs the server would refuse to start with.
	KindInvalid
	// KindInstalled is a name that is taken, without Replace.
	KindInstalled
	// KindNotInstalled is a name nothing is installed under.
	KindNotInstalled
	// KindBusy is another install or uninstall holding the directory.
	KindBusy
)

// Error is a refusal. Nothing in the packs directory changed.
type Error struct {
	Kind    Kind
	Message string
	// Digest is the source manifest's own digest, on a KindDigestRequired.
	Digest string
	// Issues is every problem the pack validator found, on a KindInvalid
	// whose cause is the pack itself.
	Issues []nodepack.Issue
}

func (e *Error) Error() string { return e.Message }

func refuse(kind Kind, format string, args ...any) *Error {
	return &Error{Kind: kind, Message: fmt.Sprintf(format, args...)}
}
