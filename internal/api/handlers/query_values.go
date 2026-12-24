package handlers

import (
	"fmt"
	"net/url"
	"strings"

	"github.com/danielgtaylor/huma/v2"
)

// repeatedQuery reads every value of the named query parameters as the caller
// wrote them, in order.
//
// The framework and url.URL.Query lose some of them without a word: a list
// whose first value is empty is taken for an absent one, and a pair with a raw
// ";" or a broken percent escape is skipped. Where lists belong together by
// position, one lost value moves the rest onto a neighbour. So a ";" is a
// character like any other here, and what cannot be decoded is a problem of
// the request, never a value that is missing.
func repeatedQuery(ctx huma.Context, names ...string) (map[string][]string, []error) {
	location := ctx.URL()
	found := make(map[string][]string, len(names))
	for _, name := range names {
		found[name] = nil
	}
	var problems []error
	for _, pair := range strings.Split(location.RawQuery, "&") {
		rawName, rawValue, _ := strings.Cut(pair, "=")
		name, err := url.QueryUnescape(rawName)
		if err != nil {
			continue
		}
		if _, wanted := found[name]; !wanted {
			// Some HTTP clients write a list as name[]=. Unknown names are
			// ignored, and a filter ignored would list everything.
			if plain, list := strings.CutSuffix(name, "[]"); list {
				if _, wanted := found[plain]; wanted {
					problems = append(problems, &huma.ErrorDetail{
						Location: "query." + name, Value: rawValue,
						Message: "write a list by repeating " + plain + "=, without the brackets",
					})
				}
			}
			continue
		}
		value, err := url.QueryUnescape(rawValue)
		if err != nil {
			problems = append(problems, &huma.ErrorDetail{
				Location: "query." + name, Value: rawValue,
				Message: "not a valid percent-encoded value: write a literal % as %25",
			})
			continue
		}
		found[name] = append(found[name], value)
	}

	return found, problems
}

// repeatedFilter reads a list whose every entry narrows a listing, at most
// limit of them. An entry that was lost would answer with more than was asked
// for. read is what the framework made of the list, and has checked already.
func repeatedFilter(ctx huma.Context, name string, read []string, limit int) ([]string, []error) {
	found, problems := repeatedQuery(ctx, name)
	values := found[name]
	if allBlank(values) {
		return nil, problems
	}
	if len(values) > limit && len(read) <= limit {
		problems = append(problems, &huma.ErrorDetail{
			Location: "query." + name, Message: fmt.Sprintf("expected at most %d values, got %d", limit, len(values)),
		})
	}

	return values, problems
}
