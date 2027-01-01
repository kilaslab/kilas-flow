package credentials

import (
	"encoding/json"
	"net/http"
	"net/url"
	"sort"
	"strings"

	"github.com/kilaslab/kilas-flow/internal/execution"
)

// minimumScrubbedLength is the shortest secret value scrubbed out of text.
//
// Replacing a one- or two-character value everywhere it occurs would turn
// every message into a row of markers without protecting anything: a secret
// that short is guessed, not leaked. The community-node sidecar's scrubber
// draws the same line.
const minimumScrubbedLength = 4

// minimumPathSecretLength is the shortest last part of a secret URL's path that
// is withheld on its own. A shorter one is a word, such as "webhook".
const minimumPathSecretLength = 20

// SecretValues lists the values of a resolved credential that must never
// appear in text the runtime keeps: its secret fields, in every form a request
// may have written them.
//
// The type's own Secrets decide which fields those are, so a base URL or a
// header name — which appear in ordinary diagnostics — is left alone. A type
// this server does not know has every field treated as secret, because there
// is no declaration to trust. Each value is listed as written, trimmed, and
// escaped the way a query value or a path segment escapes it, since that is
// the form a URL-borne secret takes inside an error. A secret that is a JSON
// object, as an httpCustomAuth template is, contributes every string inside
// it, which is where the header and query values it sends live.
//
// A service also shows a secret in the form it was sent in: a user name and a
// password sent as HTTP basic authentication are one base64 text, and a secret
// that is a whole URL, as a Discord webhook's is, shows as its path alone.
//
// The list is longest first, so a secret that contains another is replaced
// whole rather than leaving its remainder behind.
func SecretValues(typeID string, fields map[string]string) []string {
	keys := make([]string, 0, len(fields))
	credentialType, known := Default().look(typeID)
	if known {
		keys = append(keys, credentialType.Secrets...)
	} else {
		for key := range fields {
			keys = append(keys, key)
		}
	}
	seen := map[string]bool{}
	values := make([]string, 0, len(keys))
	add := func(value string) {
		if len(value) < minimumScrubbedLength || seen[value] {
			return
		}
		seen[value] = true
		values = append(values, value)
	}
	var collect func(value string)
	collect = func(value string) {
		for _, form := range []string{value, strings.TrimSpace(value), url.QueryEscape(value), url.PathEscape(value)} {
			add(form)
		}
		var decoded any
		if strings.HasPrefix(strings.TrimSpace(value), "{") && json.Unmarshal([]byte(value), &decoded) == nil {
			for _, nested := range jsonStrings(decoded) {
				collect(nested)
			}
		}
	}
	for _, key := range keys {
		collect(fields[key])
		if address, err := url.Parse(strings.TrimSpace(fields[key])); err == nil && address.Host != "" {
			add(address.EscapedPath())
			add(address.Path)
			if last := address.Path[strings.LastIndex(address.Path, "/")+1:]; len(last) >= minimumPathSecretLength {
				add(last)
			}
		}
	}
	if descriptor := credentialType.Authenticate; descriptor != nil && descriptor.Placement == PlacementBasic && fields[descriptor.Password] != "" {
		sent := http.Request{Header: http.Header{}}
		sent.SetBasicAuth(basicUser(descriptor, fields), fields[descriptor.Password])
		encoded := strings.TrimPrefix(sent.Header.Get("Authorization"), "Basic ")
		add(encoded)
		add(url.QueryEscape(encoded))
	}
	sort.SliceStable(values, func(left, right int) bool { return len(values[left]) > len(values[right]) })
	return values
}

// jsonStrings lists every string value inside a decoded JSON document.
func jsonStrings(value any) []string {
	switch typed := value.(type) {
	case string:
		return []string{typed}
	case map[string]any:
		var found []string
		for _, nested := range typed {
			found = append(found, jsonStrings(nested)...)
		}
		return found
	case []any:
		var found []string
		for _, nested := range typed {
			found = append(found, jsonStrings(nested)...)
		}
		return found
	default:
		return nil
	}
}

// ScrubText replaces every occurrence of each known secret value in text with
// the execution redaction marker.
//
// The values are known exactly — they were just resolved — so matching them
// cannot misfire on ordinary text the way guessing at secrets from their shape
// did. An empty value is skipped rather than matched everywhere.
//
// A node cuts a long answer before its error gets here, which can leave the
// first part of a value with no end to match, so that part goes as well.
func ScrubText(text string, secrets []string) string {
	for _, secret := range secrets {
		if secret == "" {
			continue
		}
		if strings.Contains(text, secret) {
			text = strings.ReplaceAll(text, secret, execution.RedactedValue)
		}
		text = scrubCut(text, secret)
	}
	return text
}

// cutSecretMinimum is the shortest beginning of a secret that is withheld where
// a text was cut: a shorter one is likely an ordinary word, and tells little.
const cutSecretMinimum = 8

// scrubCut withholds the beginning of secret where text was cut inside it: at
// its end, or before the "…" a cut is marked with.
func scrubCut(text, secret string) string {
	if len(secret) <= cutSecretMinimum || !strings.Contains(text, secret[:cutSecretMinimum]) {
		return text
	}
	parts := strings.Split(text, "…")
	for index, part := range parts {
		for length := min(len(secret)-1, len(part)); length >= cutSecretMinimum; length-- {
			if strings.HasSuffix(part, secret[:length]) {
				parts[index] = part[:len(part)-length] + execution.RedactedValue
				break
			}
		}
	}
	return strings.Join(parts, "…")
}
