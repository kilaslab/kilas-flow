package workflow

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
)

// Host metadata is the embedding host's own key/value map on a workflow: an
// external reference, a folder, a flag such as "this workflow takes over the
// reply". It belongs to the host, not to the document, so it is not part of a
// revision: a save does not version it, a restore does not bring an old one
// back, and the editor never sees or sends it. The tenant's own credential
// sets it; an embed session and a scoped key cannot.
//
// The bounds keep it what it is for — a handful of short labels a host files
// and filters by — rather than a second document store.
const (
	// MaxMetadataKeys is how many keys one workflow may carry.
	MaxMetadataKeys = 32
	// MaxMetadataKeyLength is a key's length in characters (keys are ASCII,
	// so also in bytes).
	MaxMetadataKeyLength = 64
	// MaxMetadataValueBytes is one value's length in UTF-8 bytes.
	MaxMetadataValueBytes = 512
	// MaxMetadataBytes bounds the whole map, serialised as a JSON object.
	MaxMetadataBytes = 8 * 1024
)

// MetadataIssue is one reason a metadata map is refused. Path is relative to
// the map itself: "" for the whole map, ".<key>" for one entry, so a caller
// prefixes it with where the map sat in its request (body.metadata).
type MetadataIssue struct {
	Path    string
	Message string
}

// MetadataError is a refused metadata map, every issue at once so a host
// fixes them in one round trip.
type MetadataError struct {
	Issues []MetadataIssue
}

func (err *MetadataError) Error() string {
	messages := make([]string, 0, len(err.Issues))
	for _, issue := range err.Issues {
		messages = append(messages, issue.Message)
	}
	return "workflow metadata is invalid: " + strings.Join(messages, "; ")
}

// ValidMetadataKey reports whether key may name a metadata entry: 1 to 64
// characters from A-Z, a-z, 0-9 and _ . : -.
//
// The alphabet is what a host needs to namespace its keys (acme:folder,
// crm.externalRef) and nothing that needs escaping in a query string, a JSON
// path or a log line. "=" is deliberately outside it: the list filter's
// key=value syntax splits on the first one.
func ValidMetadataKey(key string) bool {
	if key == "" || len(key) > MaxMetadataKeyLength {
		return false
	}
	for index := 0; index < len(key); index++ {
		character := key[index]
		switch {
		case character >= 'a' && character <= 'z', character >= 'A' && character <= 'Z', character >= '0' && character <= '9':
		case character == '_', character == '.', character == ':', character == '-':
		default:
			return false
		}
	}
	return true
}

// ValidateMetadata checks a host metadata map against the bounds above. A nil
// or empty map is valid: it means the workflow carries none.
//
// Issues are reported in key order, so the same map is always refused with
// the same answer.
func ValidateMetadata(metadata map[string]string) error {
	if len(metadata) == 0 {
		return nil
	}
	var issues []MetadataIssue
	if len(metadata) > MaxMetadataKeys {
		issues = append(issues, MetadataIssue{
			Message: fmt.Sprintf("metadata must not have more than %d keys, got %d", MaxMetadataKeys, len(metadata)),
		})
	}
	keys := make([]string, 0, len(metadata))
	for key := range metadata {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		if !ValidMetadataKey(key) {
			issues = append(issues, MetadataIssue{
				Path: "." + key,
				Message: fmt.Sprintf("metadata key %q must be 1 to %d characters from A-Z, a-z, 0-9, _ . : and -",
					key, MaxMetadataKeyLength),
			})
		}
		if value := metadata[key]; len(value) > MaxMetadataValueBytes {
			issues = append(issues, MetadataIssue{
				Path:    "." + key,
				Message: fmt.Sprintf("metadata value of %q must not be longer than %d bytes, got %d", key, MaxMetadataValueBytes, len(value)),
			})
		}
	}
	// Only once every entry is valid on its own: a map refused for its keys
	// would otherwise also be refused for a size its bad keys made up.
	if len(issues) == 0 {
		encoded, err := json.Marshal(metadata)
		if err != nil {
			return fmt.Errorf("encode workflow metadata: %w", err)
		}
		if len(encoded) > MaxMetadataBytes {
			issues = append(issues, MetadataIssue{
				Message: fmt.Sprintf("metadata must not be larger than %d bytes as JSON, got %d", MaxMetadataBytes, len(encoded)),
			})
		}
	}
	if len(issues) > 0 {
		return &MetadataError{Issues: issues}
	}
	return nil
}
