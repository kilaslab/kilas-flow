package safehttp

import (
	"net/url"
	"slices"
	"strings"
)

// Query is the query of target with every pair in it. url.URL.Query leaves out a pair
// with a raw semicolon, which some services write into a cursor.
func Query(target *url.URL) url.Values {
	// The pairs that can be read are there also where another cannot.
	values, _ := url.ParseQuery(strings.ReplaceAll(target.RawQuery, ";", "%3B"))
	return values
}

// ChangeQuery has change work on the query of target. A pair with a raw semicolon stays
// as it is written, unless change gives its name another value.
func ChangeQuery(target *url.URL, change func(query url.Values)) {
	query := Query(target)
	written := map[string][]string{}
	var names []string
	for pair := range strings.SplitSeq(target.RawQuery, "&") {
		key, _, _ := strings.Cut(pair, "=")
		name, err := url.QueryUnescape(key)
		if pair == "" || err != nil {
			continue
		}
		written[name] = append(written[name], pair)
		if strings.Contains(pair, ";") && !slices.Contains(names, name) {
			names = append(names, name)
		}
	}
	before := make(map[string][]string, len(names))
	for _, name := range names {
		before[name] = slices.Clone(query[name])
	}
	change(query)
	var raw []string
	for _, name := range names {
		// One with a pair that could not be read is not written as it was.
		if len(written[name]) == len(before[name]) && slices.Equal(before[name], query[name]) {
			raw = append(raw, written[name]...)
			query.Del(name)
		}
	}
	if encoded := query.Encode(); encoded != "" {
		raw = append([]string{encoded}, raw...)
	}
	target.RawQuery = strings.Join(raw, "&")
}

// SameService reports whether next is at the host of first and not at a step down from
// https to http, so that what was meant for first may go there. As for a redirect, the
// port is not compared.
func SameService(first, next *url.URL) bool {
	return CredentialScope{Unbounded: true}.AllowsNext(first, next)
}
