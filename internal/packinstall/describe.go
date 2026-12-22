package packinstall

import (
	"encoding/json"
	"os"
	"path/filepath"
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
		Hosts:               hostsOf(pack),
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

// hostsOf is every address a pack names, wherever it names it.
//
// It walks the whole document rather than the few fields that hold an address
// today: a request can be overridden per operation, a picker loads from its own
// endpoint, a trigger registers itself and a credential is tested somewhere. A
// list that reads too much is a question an operator can answer; one that
// misses a host is a promise the pack does not keep.
//
// The document is the decoded pack written out again and not the manifest's
// bytes. The server decodes a repeated key by merging and ignores what follows
// the first document, so reading the bytes another way would let a manifest
// show one address here and use another.
func hostsOf(pack *nodepack.Pack) []string {
	encoded, err := nodepack.Encode(pack)
	if err != nil {
		return []string{}
	}
	var document any
	if err := json.Unmarshal(encoded, &document); err != nil {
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
			for _, address := range addressesIn(typed) {
				found[address] = true
			}
			if addressKeys[key] {
				if host := hostOfAddress(typed); host != "" {
					found[host] = true
				}
			}
			if key == "baseUrlParameter" {
				found["the node's "+typed+" parameter"] = true
			}
			if key == "baseUrlCredentialField" {
				found["the credential's "+typed+" field"] = true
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

// hostOfAddress is the scheme and host of a string that is requested, with the
// templates in them, or empty for a path below another field's address.
//
// Unlike a string that merely mentions an address, this one is an address to
// its first slash whatever characters it holds: `https://a.example'@b.example`
// goes to b.example.
func hostOfAddress(value string) string {
	value = strings.TrimSpace(value)
	lastClose := strings.LastIndex(value, "}}")
	if scheme := strings.Index(value, "://"); scheme > 0 && isScheme(value[:scheme]) {
		return value[:hostEnd(value, scheme+3, lastClose, "/?#")]
	}
	end := hostEnd(value, 0, lastClose, "/?#")
	// A template, a {path} placeholder or a colon in the first segment can
	// become a scheme and a host; without one it stays a relative path.
	if !strings.ContainsAny(value[:end], "{:") {
		return ""
	}
	// The segment may be the scheme alone, and what follows it the host.
	if rest := value[end:]; strings.HasPrefix(rest, "//") || strings.HasPrefix(rest, "/{") {
		return value
	}

	return value[:end]
}

// addressesIn is every scheme and host in a text. It reads the text once: a
// manifest may be megabytes of somebody else's making.
func addressesIn(text string) []string {
	lastClose := strings.LastIndex(text, "}}")
	var found []string
	for from := 0; ; {
		at := strings.Index(text[from:], "://")
		if at < 0 {
			return found
		}
		at += from
		start := at
		for start > from && isSchemeByte(text[start-1]) {
			start--
		}
		for start < at && !isLetter(text[start]) {
			start++
		}
		host := at + len("://")
		end := hostEnd(text, host, lastClose, "/?#\"'\\{} \t\r\n\f\v")
		if start < at && end > host {
			found = append(found, text[start:end])
		}
		from = end
	}
}

// hostEnd is where the host that starts at from ends: at the first of stops
// outside a {{ template }}. lastClose is the last "}}" of the text, found once
// by the caller, so an unclosed template is not searched for its end each time.
func hostEnd(text string, from, lastClose int, stops string) int {
	for from < len(text) {
		if strings.HasPrefix(text[from:], "{{") && lastClose >= from+2 {
			from += 2 + strings.Index(text[from+2:], "}}") + 2
			continue
		}
		if strings.IndexByte(stops, text[from]) >= 0 {
			return from
		}
		from++
	}

	return from
}

func isScheme(text string) bool {
	for index := range len(text) {
		if !isSchemeByte(text[index]) {
			return false
		}
	}

	return text != "" && isLetter(text[0])
}

func isSchemeByte(char byte) bool {
	return isLetter(char) || char >= '0' && char <= '9' || char == '+' || char == '.' || char == '-'
}

func isLetter(char byte) bool { return char >= 'a' && char <= 'z' || char >= 'A' && char <= 'Z' }
