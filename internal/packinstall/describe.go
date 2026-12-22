package packinstall

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"

	"github.com/kilaslab/kilas-flow/internal/nodepack"
)

// The kinds of pack, by what runs when a workflow reaches the node.
const (
	PackRequests = "requests"
	PackTrigger  = "trigger"
	PackModule   = "module"
)

// Pack is one pack as an operator has to judge it: what it adds and what it may
// reach. Everything in it is read from the manifest the digest covers.
type Pack struct {
	// Name is the directory the pack is installed as.
	Name        string `json:"name"`
	NodeType    string `json:"nodeType"`
	Version     string `json:"version"`
	DisplayName string `json:"displayName"`
	// Kind is requests, trigger or module.
	Kind string `json:"kind"`
	// SHA256 is the manifest's digest, the one an operator approves. For a
	// module pack it covers the module as well, because the manifest pins it.
	SHA256 string `json:"sha256"`
	// Hosts are the addresses the manifest names, and the templates that leave
	// the address to a credential or a parameter.
	Hosts []string `json:"hosts"`
	// AnyHost is a module that may make HTTP requests: its code picks the
	// address, so only the server's outbound policy limits it.
	AnyHost bool `json:"anyHost"`
	// CredentialTypes are the types the node may be given a credential of.
	CredentialTypes []string `json:"credentialTypes"`
	// AddsCredentialTypes are the types the pack declares itself.
	AddsCredentialTypes []string `json:"addsCredentialTypes"`
	// VisibleTo are the tenants the manifest limits the node to; empty is
	// every tenant.
	VisibleTo []string `json:"visibleTo"`
	Module    *Module  `json:"module,omitempty"`
}

// Module is the code half of a module pack.
type Module struct {
	File         string   `json:"file"`
	SHA256       string   `json:"sha256"`
	Capabilities []string `json:"capabilities"`
}

// ID is the node type at its version, the way the catalogue keys it.
func (pack Pack) ID() string { return pack.NodeType + "@" + pack.Version }

func describe(name string, manifest []byte, pack *nodepack.Pack) Pack {
	described := Pack{
		Name: name, NodeType: pack.Type, Version: pack.Version.String(), DisplayName: pack.DisplayName,
		Kind: PackRequests, SHA256: nodepack.Checksum(manifest),
		Hosts:               hostsOf(manifest),
		CredentialTypes:     []string{},
		AddsCredentialTypes: []string{},
		VisibleTo:           append([]string{}, pack.VisibleTo...),
	}
	if pack.CredentialType != "" {
		described.CredentialTypes = append(described.CredentialTypes, pack.CredentialType)
	}
	for _, declared := range pack.CredentialTypes {
		described.AddsCredentialTypes = append(described.AddsCredentialTypes, declared.ID)
	}
	switch {
	case pack.Module != nil:
		described.Kind = PackModule
		described.AnyHost = slices.Contains(pack.Module.Capabilities, "http")
		described.Module = &Module{
			File: pack.Module.File, SHA256: pack.Module.SHA256,
			Capabilities: append([]string{}, pack.Module.Capabilities...),
		}
		for _, credential := range pack.Module.Credentials {
			if !slices.Contains(described.CredentialTypes, credential.Type) {
				described.CredentialTypes = append(described.CredentialTypes, credential.Type)
			}
		}
	case pack.Trigger != nil:
		described.Kind = PackTrigger
	}

	return described
}

// describeInstalled reads the pack in one directory of a packs directory. The
// error is the pack's own: a manifest that is missing or does not decode.
func describeInstalled(parent, name string) (Pack, error) {
	manifest, err := os.ReadFile(filepath.Join(parent, name, nodepack.ManifestName))
	if err != nil {
		return Pack{Name: name}, err
	}
	pack, err := nodepack.Decode(manifest)
	if err != nil {
		return Pack{Name: name, SHA256: nodepack.Checksum(manifest)}, err
	}

	return describe(name, manifest, pack), nil
}

// proseKeys hold text for a person, sample data or provenance. An address in
// one is never requested.
var proseKeys = map[string]bool{
	"description": true, "label": true, "displayName": true, "documentationUrl": true, "notice": true,
	"placeholder": true, "icon": true, "generator": true, "catalogue": true, "forbiddenNote": true, "subtitle": true,
}

// addressKeys hold an address, so a template that opens one stands for the host.
var addressKeys = map[string]bool{"baseURL": true, "url": true, "endpoint": true}

var (
	// absoluteAddress is a scheme and a host, where the host may be templated.
	absoluteAddress = regexp.MustCompile(`[A-Za-z][A-Za-z0-9+.-]*://(?:\{\{.*?\}\}|[^/?#\s"'{}\\])+`)
	leadingTemplate = regexp.MustCompile(`^\s*\{\{.*?\}\}`)
)

// hostsOf is every address a manifest names, wherever it names it.
//
// It walks the document rather than the few fields that hold an address today:
// a request can be overridden per operation, a picker loads from its own
// endpoint, a trigger registers itself and a credential is tested somewhere. A
// list that reads too much is a question an operator can answer; one that
// misses a host is a promise the pack does not keep.
func hostsOf(manifest []byte) []string {
	var document any
	if err := json.Unmarshal(manifest, &document); err != nil {
		return []string{}
	}
	found := map[string]bool{}
	var walk func(key string, value any)
	walk = func(key string, value any) {
		switch typed := value.(type) {
		case map[string]any:
			for name, nested := range typed {
				if !proseKeys[name] {
					walk(name, nested)
				}
			}
		case []any:
			for _, nested := range typed {
				walk(key, nested)
			}
		case string:
			for _, address := range absoluteAddress.FindAllString(typed, -1) {
				found[address] = true
			}
			if addressKeys[key] {
				if template := leadingTemplate.FindString(typed); template != "" {
					found[strings.TrimSpace(template)] = true
				}
			}
			if key == "baseUrlParameter" {
				found["the node's "+typed+" parameter"] = true
			}
			if key == "defaultDomains" {
				found[typed] = true
			}
		}
	}
	walk("", document)

	hosts := make([]string, 0, len(found))
	for host := range found {
		hosts = append(hosts, host)
	}
	sort.Strings(hosts)

	return hosts
}
