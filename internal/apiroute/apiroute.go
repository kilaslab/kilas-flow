// Package apiroute parses and matches the path patterns API Endpoint triggers
// are served on.
//
// A pattern is what a person types in the editor — `/users/:id` under version
// `v1` — and is the public contract of an endpoint, so it is parsed strictly:
// anything this package would have to guess about is refused with a message,
// at validation time, rather than matched loosely at request time.
//
// Three facts about a pattern matter elsewhere:
//
//   - Display is the canonical spelling, `/v1/users/:id`, shown in lists and
//     the OpenAPI document.
//   - Key is the same pattern with parameter names erased, `/v1/users/:`. Two
//     endpoints with the same method and key would answer the same requests,
//     so the key is what the database holds unique per tenant: renaming a
//     parameter does not make a second endpoint.
//   - Precedence: where two patterns both match a path, a literal segment beats
//     a parameter at the first position they differ. `/users/me` therefore wins
//     over `/users/:id` whichever was activated first, which is the rule every
//     mainstream router uses and the one a reader expects.
package apiroute

import (
	"errors"
	"fmt"
	"net/url"
	"strings"
)

// Limits on a pattern. They are generous for an API and tight enough that a
// request path is matched against a handful of short slices, never parsed
// with a regular expression.
// DefaultVersion is the version segment an endpoint gets when its node does not
// name one.
const DefaultVersion = "v1"

const (
	MaxSegments      = 16
	MaxSegmentLength = 64
	MaxVersionLength = 16
	// MaxLength bounds the canonical pattern, version included. It is the
	// width of the column the pattern is stored in.
	MaxLength = 255
)

// Pattern is one parsed endpoint path.
type Pattern struct {
	// Display is the canonical pattern, version included: `/v1/users/:id`.
	Display string
	// Key is Display with parameter names erased: `/v1/users/:`.
	Key string
	// Version is the version segment, or empty when the endpoint has none.
	Version string
	// Path is the pattern without the version: `/users/:id`.
	Path     string
	segments []segment
}

type segment struct {
	literal string
	param   string
}

func (s segment) isParam() bool { return s.param != "" }

// Params lists the parameter names in the order they appear.
func (p Pattern) Params() []string {
	names := make([]string, 0, len(p.segments))
	for _, s := range p.segments {
		if s.isParam() {
			names = append(names, s.param)
		}
	}
	return names
}

// ErrInvalid is wrapped by every parse failure, so a caller can tell a bad
// pattern from anything else.
var ErrInvalid = errors.New("invalid endpoint path")

// Parse validates a version and a path and returns the pattern they make.
//
// The version is optional and must be a single plain segment (`v1`, `2026-01`).
// The path must start with `/`. Each segment is either a literal of unreserved
// URL characters or `:name`, where name is a letter followed by letters, digits
// or underscores, unique within the pattern. `/` alone is the root.
func Parse(version, path string) (Pattern, error) {
	version = strings.TrimSpace(version)
	path = strings.TrimSpace(path)
	if version != "" {
		if len(version) > MaxVersionLength {
			return Pattern{}, fmt.Errorf("%w: the version %q is longer than %d characters", ErrInvalid, version, MaxVersionLength)
		}
		if !isLiteral(version) {
			return Pattern{}, fmt.Errorf("%w: the version %q may only use letters, digits, '.', '_', '-' and '~'", ErrInvalid, version)
		}
	}
	if path == "" {
		return Pattern{}, fmt.Errorf("%w: the path is empty; use / for the root", ErrInvalid)
	}
	if !strings.HasPrefix(path, "/") {
		return Pattern{}, fmt.Errorf("%w: the path %q must start with /", ErrInvalid, path)
	}
	trimmed := strings.TrimSuffix(path[1:], "/")
	var raw []string
	if trimmed != "" {
		raw = strings.Split(trimmed, "/")
	}
	pattern := Pattern{Version: version}
	if version != "" {
		pattern.segments = append(pattern.segments, segment{literal: version})
	}
	seen := map[string]bool{}
	for _, part := range raw {
		if part == "" {
			return Pattern{}, fmt.Errorf("%w: the path %q has an empty segment (//)", ErrInvalid, path)
		}
		if len(part) > MaxSegmentLength {
			return Pattern{}, fmt.Errorf("%w: the segment %q is longer than %d characters", ErrInvalid, part, MaxSegmentLength)
		}
		if name, isParam := strings.CutPrefix(part, ":"); isParam {
			if !isParamName(name) {
				return Pattern{}, fmt.Errorf("%w: %q is not a parameter name; use a letter followed by letters, digits or _", ErrInvalid, part)
			}
			if seen[name] {
				return Pattern{}, fmt.Errorf("%w: the parameter :%s appears twice", ErrInvalid, name)
			}
			seen[name] = true
			pattern.segments = append(pattern.segments, segment{param: name})
			continue
		}
		if strings.ContainsAny(part, "*{}") {
			return Pattern{}, fmt.Errorf("%w: %q uses a wildcard, which endpoints do not support; name each segment or use :param", ErrInvalid, part)
		}
		if !isLiteral(part) {
			return Pattern{}, fmt.Errorf("%w: the segment %q may only use letters, digits, '.', '_', '-' and '~'", ErrInvalid, part)
		}
		pattern.segments = append(pattern.segments, segment{literal: part})
	}
	if len(pattern.segments) > MaxSegments {
		return Pattern{}, fmt.Errorf("%w: the path has more than %d segments", ErrInvalid, MaxSegments)
	}
	var display, key, bare strings.Builder
	for index, s := range pattern.segments {
		display.WriteByte('/')
		key.WriteByte('/')
		if s.isParam() {
			display.WriteString(":" + s.param)
			key.WriteString(":")
		} else {
			display.WriteString(s.literal)
			key.WriteString(s.literal)
		}
		if version != "" && index == 0 {
			continue
		}
		bare.WriteByte('/')
		if s.isParam() {
			bare.WriteString(":" + s.param)
		} else {
			bare.WriteString(s.literal)
		}
	}
	if display.Len() > MaxLength {
		return Pattern{}, fmt.Errorf("%w: the path is longer than %d characters", ErrInvalid, MaxLength)
	}
	pattern.Display = display.String()
	pattern.Key = key.String()
	pattern.Path = bare.String()
	if pattern.Display == "" {
		pattern.Display, pattern.Key = "/", "/"
	}
	if pattern.Path == "" {
		pattern.Path = "/"
	}
	return pattern, nil
}

// MustParse is Parse for patterns known at compile time.
func MustParse(version, path string) Pattern {
	pattern, err := Parse(version, path)
	if err != nil {
		panic(err)
	}
	return pattern
}

// ParseDisplay re-reads a canonical Display string, the form the database
// keeps. The version cannot be recovered from the display alone, so it is
// passed back by the caller that stored it.
func ParseDisplay(version, display string) (Pattern, error) {
	if version == "" {
		return Parse("", display)
	}
	rest, found := strings.CutPrefix(display, "/"+version)
	if !found {
		return Pattern{}, fmt.Errorf("%w: %q does not start with its version %q", ErrInvalid, display, version)
	}
	if rest == "" {
		rest = "/"
	}
	return Parse(version, rest)
}

// SplitPath turns a request path (already stripped of the tenant prefix) into
// decoded segments. It refuses what no pattern can match rather than
// normalising it: an empty segment, a dot segment, or a segment that does not
// decode. A trailing slash is ignored, so `/users/` reads as `/users`.
func SplitPath(escaped string) ([]string, bool) {
	trimmed := strings.TrimSuffix(strings.TrimPrefix(escaped, "/"), "/")
	if trimmed == "" {
		return nil, true
	}
	parts := strings.Split(trimmed, "/")
	if len(parts) > MaxSegments {
		return nil, false
	}
	for index, part := range parts {
		if part == "" || part == "." || part == ".." {
			return nil, false
		}
		decoded, err := url.PathUnescape(part)
		if err != nil || decoded == "" || decoded == "." || decoded == ".." || strings.Contains(decoded, "/") {
			// An encoded slash inside a value would let one segment stand for
			// two, and an encoded dot segment (%2e%2e) would hand a workflow a
			// ".." to build a downstream path from; refusing both keeps segment
			// boundaries those of the URL.
			return nil, false
		}
		parts[index] = decoded
	}
	return parts, true
}

// Match reports whether decoded request segments match the pattern and, when
// they do, the parameter values by name.
func (p Pattern) Match(parts []string) (map[string]string, bool) {
	if len(parts) != len(p.segments) {
		return nil, false
	}
	var params map[string]string
	for index, s := range p.segments {
		if s.isParam() {
			if params == nil {
				params = make(map[string]string, 2)
			}
			params[s.param] = parts[index]
			continue
		}
		if parts[index] != s.literal {
			return nil, false
		}
	}
	if params == nil {
		params = map[string]string{}
	}
	return params, true
}

// MoreSpecific reports whether a should be preferred over b when both match
// a path: at the first segment where one is a literal and the other a
// parameter, the literal wins. Patterns of equal shape are not more specific
// than each other.
func MoreSpecific(a, b Pattern) bool {
	limit := min(len(a.segments), len(b.segments))
	for index := 0; index < limit; index++ {
		aParam, bParam := a.segments[index].isParam(), b.segments[index].isParam()
		if aParam != bParam {
			return !aParam
		}
	}
	return false
}

// Overlaps reports whether some request path matches both a and b: they have
// the same number of segments and, at every position, either one of them is a
// parameter or both are the same literal.
//
// Two patterns that overlap without being the same shape are both served, and
// the router picks between them by MoreSpecific. That is fine within one
// author's API, and it is why activation does not refuse it in general. It is
// what a caller that may not open the other workflow must not be able to do:
// a literal over somebody else's parameter takes that path's requests from
// them, and a parameter under somebody else's literals answers the paths they
// left unserved.
func Overlaps(a, b Pattern) bool {
	if len(a.segments) != len(b.segments) {
		return false
	}
	for index := range a.segments {
		left, right := a.segments[index], b.segments[index]
		if left.isParam() || right.isParam() {
			continue
		}
		if left.literal != right.literal {
			return false
		}
	}
	return true
}

// Unanchored reports whether the pattern has a path segment and every path
// segment is a parameter: /:a, or /v1/:a/:b. Such a pattern answers every path
// of its length, the version aside, so it claims requests no author has named
// yet. The root, /, has no path segment and answers only itself.
func (p Pattern) Unanchored() bool {
	path := p.segments
	if p.Version != "" && len(path) > 0 {
		path = path[1:]
	}
	if len(path) == 0 {
		return false
	}
	for _, s := range path {
		if !s.isParam() {
			return false
		}
	}
	return true
}

func isLiteral(value string) bool {
	if value == "" {
		return false
	}
	for _, r := range value {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
		case r == '-', r == '.', r == '_', r == '~':
		default:
			return false
		}
	}
	return value != "." && value != ".."
}

func isParamName(name string) bool {
	if name == "" || len(name) > MaxSegmentLength {
		return false
	}
	for index, r := range name {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z':
		case index > 0 && (r >= '0' && r <= '9' || r == '_'):
		default:
			return false
		}
	}
	return true
}
