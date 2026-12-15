package apiroute

import (
	"strings"
	"testing"
)

// The fuzz targets below check the properties the endpoint router and the
// activation guard rely on. Their seeds run with every `go test`; run one for
// longer with, for example:
//
//	go test ./internal/apiroute -run '^$' -fuzz FuzzRouting -fuzztime 60s

// FuzzParse: a pattern that parses is within its limits and reads back
// unchanged from the spelling the database keeps.
func FuzzParse(f *testing.F) {
	for _, seed := range [][2]string{
		{"v1", "/users/:id"}, {"", "/"}, {"v1", "/"}, {"2026-01", "/a/b/c/"},
		{"v1", "/users/:id/orders/:order_id"}, {"", "/:kind"}, {"v~1", "/a.b/_c/-d"},
		{"v1", "//x"}, {"v1", "/a/:id/:id"}, {"v1", "/a/*"}, {"v1", "/%2e%2e"},
		{"v1", "/" + strings.Repeat("a/", 17)}, {"..", "/x"}, {"v1", " /x/ "},
	} {
		f.Add(seed[0], seed[1])
	}
	f.Fuzz(func(t *testing.T, version, path string) {
		pattern, err := Parse(version, path)
		if err != nil {
			return
		}
		if len(pattern.Display) > MaxLength {
			t.Fatalf("Display %q is longer than %d", pattern.Display, MaxLength)
		}
		if len(pattern.segments) > MaxSegments {
			t.Fatalf("%q has %d segments, more than %d", pattern.Display, len(pattern.segments), MaxSegments)
		}
		if pattern.Key != keyOf(pattern) {
			t.Fatalf("Key %q is not Display %q with its parameter names erased", pattern.Key, pattern.Display)
		}
		again, err := ParseDisplay(pattern.Version, pattern.Display)
		if err != nil {
			t.Fatalf("ParseDisplay(%q, %q) refused a pattern Parse accepted: %v", pattern.Version, pattern.Display, err)
		}
		if again.Display != pattern.Display || again.Key != pattern.Key || again.Path != pattern.Path {
			t.Fatalf("ParseDisplay round trip changed %+v into %+v", pattern, again)
		}
		// A request spelled like the pattern's literals is matched by it,
		// whatever the parameters hold.
		parts := make([]string, len(pattern.segments))
		for index, s := range pattern.segments {
			parts[index] = s.literal
			if s.isParam() {
				parts[index] = "value"
			}
		}
		if _, ok := pattern.Match(parts); !ok {
			t.Fatalf("%q does not match its own shape %q", pattern.Display, parts)
		}
	})
}

// FuzzRouting: for any two patterns and any request path,
//   - SplitPath never yields a segment that could change the path's shape;
//   - a request both patterns match means Overlaps reports them, both ways,
//     which is what lets the activation guard find every route another
//     workflow would lose requests to;
//   - MoreSpecific never prefers each over the other, and never prefers
//     either of two patterns of the same shape;
//   - Unanchored is true only for a pattern that matches every path of its
//     length under its version.
func FuzzRouting(f *testing.F) {
	for _, seed := range [][5]string{
		{"v1", "/users/:id", "v1", "/users/me", "/v1/users/me"},
		{"v1", "/:a/:b", "v1", "/orders/:id", "/v1/orders/7"},
		{"v1", "/a/:x/c", "v1", "/a/b/:y", "/v1/a/b/c"},
		{"", "/:kind", "", "/report", "/report/"},
		{"v1", "/x", "v2", "/x", "/v1/x"},
		{"v1", "/x/:id", "v1", "/x/:id/y", "/v1/x/%2F"},
		{"v1", "/f/:id", "v1", "/f/:id", "/v1/f/..%2f"},
		{"v1", "/a~b/:id", "v1", "/:p/:q", "/v1/a%7Eb/1"},
	} {
		f.Add(seed[0], seed[1], seed[2], seed[3], seed[4])
	}
	f.Fuzz(func(t *testing.T, versionA, pathA, versionB, pathB, request string) {
		parts, ok := SplitPath(request)
		if ok {
			if len(parts) > MaxSegments {
				t.Fatalf("SplitPath(%q) gave %d segments", request, len(parts))
			}
			for _, part := range parts {
				if part == "" || part == "." || part == ".." || strings.Contains(part, "/") {
					t.Fatalf("SplitPath(%q) gave the segment %q", request, part)
				}
			}
		}
		a, errA := Parse(versionA, pathA)
		b, errB := Parse(versionB, pathB)
		if errA != nil || errB != nil {
			return
		}
		if Overlaps(a, b) != Overlaps(b, a) {
			t.Fatalf("Overlaps(%q, %q) is not symmetric", a.Display, b.Display)
		}
		if MoreSpecific(a, b) && MoreSpecific(b, a) {
			t.Fatalf("%q and %q are each more specific than the other", a.Display, b.Display)
		}
		if a.Key == b.Key && (MoreSpecific(a, b) || MoreSpecific(b, a)) {
			t.Fatalf("%q and %q have one shape but one is preferred", a.Display, b.Display)
		}
		if a.Key == b.Key && !Overlaps(a, b) {
			t.Fatalf("%q and %q have one shape but do not overlap", a.Display, b.Display)
		}
		if ok {
			_, matchA := a.Match(parts)
			_, matchB := b.Match(parts)
			if matchA && matchB && !Overlaps(a, b) {
				t.Fatalf("%q and %q both match %q but Overlaps says no", a.Display, b.Display, request)
			}
			if a.Unanchored() && len(parts) == len(a.segments) && (a.Version == "" || parts[0] == a.Version) {
				if _, match := a.Match(parts); !match {
					t.Fatalf("unanchored %q does not match %q", a.Display, request)
				}
			}
		}
	})
}

func keyOf(p Pattern) string {
	var key strings.Builder
	for _, s := range p.segments {
		key.WriteByte('/')
		if s.isParam() {
			key.WriteByte(':')
		} else {
			key.WriteString(s.literal)
		}
	}
	if key.Len() == 0 {
		return "/"
	}
	return key.String()
}
