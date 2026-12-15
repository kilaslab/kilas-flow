package apiroute

import (
	"errors"
	"reflect"
	"sort"
	"strings"
	"testing"
)

func TestParseCanonicalisesDisplayKeyAndPath(t *testing.T) {
	cases := []struct {
		version, path          string
		display, key, bareWant string
		params                 []string
	}{
		{"v1", "/users/:id", "/v1/users/:id", "/v1/users/:", "/users/:id", []string{"id"}},
		{"", "/users/:id", "/users/:id", "/users/:", "/users/:id", []string{"id"}},
		{"v1", "/", "/v1", "/v1", "/", []string{}},
		{"", "/", "/", "/", "/", []string{}},
		// A trailing slash is the same endpoint, not a second one.
		{"v2", "/orders/", "/v2/orders", "/v2/orders", "/orders", []string{}},
		{" v1 ", "  /a/:x/b/:y_2 ", "/v1/a/:x/b/:y_2", "/v1/a/:/b/:", "/a/:x/b/:y_2", []string{"x", "y_2"}},
	}
	for _, c := range cases {
		pattern, err := Parse(c.version, c.path)
		if err != nil {
			t.Fatalf("Parse(%q, %q) = %v", c.version, c.path, err)
		}
		if pattern.Display != c.display || pattern.Key != c.key || pattern.Path != c.bareWant {
			t.Errorf("Parse(%q, %q) = display %q key %q path %q, want %q %q %q",
				c.version, c.path, pattern.Display, pattern.Key, pattern.Path, c.display, c.key, c.bareWant)
		}
		if got := pattern.Params(); !reflect.DeepEqual(got, c.params) {
			t.Errorf("Parse(%q, %q).Params() = %v, want %v", c.version, c.path, got, c.params)
		}
		again, err := ParseDisplay(pattern.Version, pattern.Display)
		if err != nil || again.Display != pattern.Display || again.Key != pattern.Key {
			t.Errorf("ParseDisplay round trip of %q = %+v, %v", pattern.Display, again, err)
		}
	}
}

func TestRenamingAParameterKeepsTheKey(t *testing.T) {
	a := MustParse("v1", "/users/:id")
	b := MustParse("v1", "/users/:userId")
	if a.Key != b.Key {
		t.Fatalf("keys differ: %q vs %q — renaming a parameter must not make a second endpoint", a.Key, b.Key)
	}
	if MustParse("v2", "/users/:id").Key == a.Key {
		t.Fatal("v1 and v2 share a key; versions must be separate endpoints")
	}
}

func TestParseRefusesWhatItWouldHaveToGuessAbout(t *testing.T) {
	cases := []struct{ version, path, want string }{
		{"v1", "", "empty"},
		{"v1", "users", "must start with /"},
		{"v1", "/users//:id", "empty segment"},
		{"v1", "/users/:", "not a parameter name"},
		{"v1", "/users/:1id", "not a parameter name"},
		{"v1", "/users/:id-x", "not a parameter name"},
		{"v1", "/a/:id/b/:id", "appears twice"},
		{"v1", "/files/*", "wildcard"},
		{"v1", "/files/{name}", "wildcard"},
		{"v1", "/a b", "may only use"},
		{"v1", "/café", "may only use"},
		{"v1", "/a/../b", "may only use"},
		{"v1/x", "/a", "version"},
		{"v:1", "/a", "version"},
		{strings.Repeat("v", MaxVersionLength+1), "/a", "longer than"},
		{"", "/" + strings.Repeat("a", MaxSegmentLength+1), "longer than"},
		{"", strings.Repeat("/a", MaxSegments+1), "more than"},
		{"v1", strings.Repeat("/"+strings.Repeat("a", 60), 5), "longer than 255"},
		// The version counts towards the segment limit.
		{"v1", strings.Repeat("/a", MaxSegments), "more than"},
	}
	for _, c := range cases {
		_, err := Parse(c.version, c.path)
		if err == nil {
			t.Errorf("Parse(%q, %q) succeeded, want an error mentioning %q", c.version, c.path, c.want)
			continue
		}
		if !errors.Is(err, ErrInvalid) {
			t.Errorf("Parse(%q, %q) error %v does not wrap ErrInvalid", c.version, c.path, err)
		}
		if !strings.Contains(err.Error(), c.want) {
			t.Errorf("Parse(%q, %q) = %q, want it to mention %q", c.version, c.path, err, c.want)
		}
	}
}

func TestSplitPathDecodesOnceAndRefusesAmbiguity(t *testing.T) {
	ok := map[string][]string{
		"":                  nil,
		"/":                 nil,
		"/v1/users/42":      {"v1", "users", "42"},
		"/v1/users/42/":     {"v1", "users", "42"},
		"/v1/q/a%20b":       {"v1", "q", "a b"},
		"/v1/q/%25":         {"v1", "q", "%"},
		"/v1/users/j%C3%B6": {"v1", "users", "jö"},
	}
	for in, want := range ok {
		got, valid := SplitPath(in)
		if !valid || !reflect.DeepEqual(got, want) {
			t.Errorf("SplitPath(%q) = %q, %v; want %q, true", in, got, valid, want)
		}
	}
	for _, bad := range []string{
		"/v1//users",   // empty segment
		"/v1/./users",  // dot segment
		"/v1/../users", // traversal
		"/v1/a%2Fb",    // encoded slash would split one segment in two
		"/v1/%2e%2e",   // an encoded dot segment is still a dot segment
		"/v1/%2E",      // in either case
		"/v1/.%2e",     // or half encoded
		"/v1/%zz",      // undecodable
		"/v1/%00x/%",   // trailing bad escape
		strings.Repeat("/a", MaxSegments+1),
	} {
		if got, valid := SplitPath(bad); valid {
			t.Errorf("SplitPath(%q) = %q, true; want it refused", bad, got)
		}
	}
}

func TestMatchBindsParametersAndRequiresEveryLiteral(t *testing.T) {
	pattern := MustParse("v1", "/orders/:orderId/items/:itemId")
	params, ok := pattern.Match([]string{"v1", "orders", "o 1", "items", "7"})
	if !ok || params["orderId"] != "o 1" || params["itemId"] != "7" || len(params) != 2 {
		t.Fatalf("Match = %v, %v", params, ok)
	}
	for _, miss := range [][]string{
		{"v1", "orders", "o1", "items"},
		{"v1", "orders", "o1", "items", "7", "extra"},
		{"v2", "orders", "o1", "items", "7"},
		{"v1", "order", "o1", "items", "7"},
		nil,
	} {
		if _, ok := pattern.Match(miss); ok {
			t.Errorf("Match(%q) matched", miss)
		}
	}
	root := MustParse("", "/")
	if params, ok := root.Match(nil); !ok || len(params) != 0 {
		t.Fatalf("root Match(nil) = %v, %v", params, ok)
	}
}

func TestLiteralBeatsParameterAtTheFirstDifference(t *testing.T) {
	patterns := []Pattern{
		MustParse("v1", "/users/:id"),
		MustParse("v1", "/users/me"),
		MustParse("v1", "/:kind/me"),
	}
	sort.SliceStable(patterns, func(i, j int) bool { return MoreSpecific(patterns[i], patterns[j]) })
	got := []string{patterns[0].Display, patterns[1].Display, patterns[2].Display}
	want := []string{"/v1/users/me", "/v1/users/:id", "/v1/:kind/me"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("order = %v, want %v", got, want)
	}
	if MoreSpecific(MustParse("v1", "/a/:x"), MustParse("v1", "/a/:y")) {
		t.Fatal("two patterns of the same shape must not rank above each other")
	}
}

func TestOverlapsWhenSomePathMatchesBoth(t *testing.T) {
	cases := []struct {
		name     string
		a, b     Pattern
		overlaps bool
	}{
		{"a literal over a parameter", MustParse("v1", "/users/me"), MustParse("v1", "/users/:id"), true},
		{"a parameter under a literal", MustParse("v1", "/users/:id"), MustParse("v1", "/users/me"), true},
		{"the same shape, renamed", MustParse("v1", "/users/:id"), MustParse("v1", "/users/:userId"), true},
		{"the same literal path", MustParse("v1", "/health"), MustParse("v1", "/health"), true},
		{"parameters crossing", MustParse("", "/:kind/me"), MustParse("", "/users/:id"), true},
		{"the version spelled in the path", MustParse("v1", "/users/:id"), MustParse("", "/v1/users/me"), true},
		{"a parameter where the version is", MustParse("", "/:any/users/me"), MustParse("v1", "/users/:id"), true},
		{"the root and the root", MustParse("", "/"), MustParse("", "/"), true},
		{"different literals", MustParse("v1", "/users/me"), MustParse("v1", "/users/you"), false},
		{"different versions", MustParse("v1", "/users/:id"), MustParse("v2", "/users/:id"), false},
		{"one segment longer", MustParse("v1", "/users/:id"), MustParse("v1", "/users/:id/orders"), false},
		{"the root and one segment", MustParse("", "/"), MustParse("", "/:id"), false},
		{"literals differing only in case", MustParse("", "/Users"), MustParse("", "/users"), false},
		{"a later literal differs", MustParse("", "/:a/x"), MustParse("", "/:b/y"), false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := Overlaps(c.a, c.b); got != c.overlaps {
				t.Fatalf("Overlaps(%s, %s) = %v, want %v", c.a.Display, c.b.Display, got, c.overlaps)
			}
			if got := Overlaps(c.b, c.a); got != c.overlaps {
				t.Fatalf("Overlaps is not symmetric for %s and %s", c.a.Display, c.b.Display)
			}
			// Overlap means some path matches both, which Match can confirm:
			// substitute each parameter with the other side's literal.
			if c.overlaps {
				parts := make([]string, len(c.a.segments))
				for i := range parts {
					switch {
					case !c.a.segments[i].isParam():
						parts[i] = c.a.segments[i].literal
					case !c.b.segments[i].isParam():
						parts[i] = c.b.segments[i].literal
					default:
						parts[i] = "x"
					}
				}
				if _, ok := c.a.Match(parts); !ok {
					t.Fatalf("%s does not match %v", c.a.Display, parts)
				}
				if _, ok := c.b.Match(parts); !ok {
					t.Fatalf("%s does not match %v", c.b.Display, parts)
				}
			}
		})
	}
}

func TestUnanchoredIsEveryPathSegmentAParameter(t *testing.T) {
	for _, c := range []struct {
		pattern    Pattern
		unanchored bool
	}{
		{MustParse("", "/:a"), true},
		{MustParse("v1", "/:a"), true},
		{MustParse("v1", "/:a/:b"), true},
		{MustParse("", "/:a/:b/:c"), true},
		{MustParse("", "/"), false},
		{MustParse("v1", "/"), false},
		{MustParse("v1", "/users/:id"), false},
		{MustParse("", "/:a/me"), false},
		{MustParse("", "/v1/:a"), false},
	} {
		if got := c.pattern.Unanchored(); got != c.unanchored {
			t.Errorf("%s.Unanchored() = %v, want %v", c.pattern.Display, got, c.unanchored)
		}
	}
}
