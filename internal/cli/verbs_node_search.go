package cli

import (
	"encoding/json"
	"flag"
	"slices"
	"sort"
	"strings"
	"unicode"
)

// The node search: the catalogue by what a node is for.
//
// `node list` answers with every definition whole, over a megabyte of
// parameters, and an agent that wants to know which node sends a Telegram
// message has no room for it. `node search` answers with one line's worth for
// each of the best matches, and `node describe` has the rest of the one it
// picks.

const (
	nodeSearchDefaultLimit = 10
	nodeSearchMaxLimit     = 50
)

// nodeSearchVerb is registered beside the other node verbs (verbs_node.go).
func nodeSearchVerb() Verb {
	return Verb{
		Path:      "node search",
		Example:   `kilasflow node search "send telegram message"`,
		Operation: "list-node-types",
		Summary:   "find node types by what they do (`--category`, `--limit`), best match first",
		Args:      []Arg{arg("query")},
		Flags:     registerNodeSearchFlags,
		Run:       runNodeSearch,
		Human:     humanResourceList("type", "version", "displayName", "description"),
	}
}

type nodeSearchFlags struct {
	category string
	limit    int
}

func registerNodeSearchFlags(fs *flag.FlagSet) any {
	flags := &nodeSearchFlags{}
	fs.StringVar(&flags.category, "category", "", "only node types of this category, such as Triggers or Database")
	fs.IntVar(&flags.limit, "limit", nodeSearchDefaultLimit, "how many matches to print, 50 at most")

	return flags
}

// nodeMatch is one node type as a search prints it.
type nodeMatch struct {
	Type        string          `json:"type"`
	Version     json.RawMessage `json:"version"`
	DisplayName string          `json:"displayName"`
	Description string          `json:"description"`
	Category    string          `json:"category"`
	// Credentials are the credential types the node can sign in with.
	Credentials []string `json:"credentials,omitempty"`
	// Trigger marks a type that starts a workflow and takes no connection.
	Trigger bool `json:"trigger,omitempty"`
	// Unavailable is why this server does not run the type, and Trial marks an
	// experiment.
	Unavailable string `json:"unavailable,omitempty"`
	Trial       bool   `json:"trial,omitempty"`

	score   int
	version float64
}

// catalogueNode is as much of a definition as a search reads.
type catalogueNode struct {
	Type        string          `json:"type"`
	Version     json.RawMessage `json:"version"`
	DisplayName string          `json:"displayName"`
	Description string          `json:"description"`
	Category    string          `json:"category"`
	Codex       struct {
		Aliases []string `json:"aliases"`
	} `json:"codex"`
	Credentials []struct {
		Type string `json:"type"`
	} `json:"credentials"`
	Unavailable string `json:"unavailable"`
	Trial       bool   `json:"trial"`
}

// nodeSearchHidden are types no person or agent adds to a workflow: what an
// import leaves for a node this server does not have, and notes.
var nodeSearchHidden = []string{"kilasflow.unsupported", "kilasflow.foreignCode", "kilasflow.apiTemplateIo"}

func runNodeSearch(ctx *Context, args []string) error {
	query, err := requireOneID(args, "query")
	if err != nil {
		return err
	}
	flags, ok := ctx.VerbFlags.(*nodeSearchFlags)
	if !ok {
		return usageError("the node search verb was registered without its flags")
	}
	if flags.limit < 1 || flags.limit > nodeSearchMaxLimit {
		return usageError("--limit takes 1 to %d", nodeSearchMaxLimit)
	}

	list, err := ctx.listPage("/node-types", nil)
	if err != nil {
		return err
	}

	matches := searchNodes(list.Items, query, flags.category)
	total := len(matches)
	if len(matches) > flags.limit {
		matches = matches[:flags.limit]
	}

	types := make([]string, 0, len(matches))
	for _, match := range matches {
		types = append(types, match.Type)
	}
	ctx.Data = map[string]any{"items": matches, "count": len(matches), "matched": total}
	ctx.Primary = strings.Join(types, "\n")

	return nil
}

// searchNodes ranks the catalogue against a query. Every word counts by where
// it is found, the name before the aliases before the description, and a node
// that answers more of the words comes before one that answers fewer. A word
// that matches nothing costs nothing, so a whole sentence is a fine query.
func searchNodes(items []json.RawMessage, query, category string) []nodeMatch {
	words := searchWords(query)
	best := make(map[string]nodeMatch, len(items))

	for _, item := range items {
		var node catalogueNode
		if err := json.Unmarshal(item, &node); err != nil || node.Type == "" || slices.Contains(nodeSearchHidden, node.Type) {
			continue
		}
		if category = strings.TrimSpace(category); category != "" && !strings.EqualFold(node.Category, category) {
			continue
		}
		score := scoreNode(node, words)
		if score == 0 {
			continue
		}
		match := nodeMatch{
			Type: node.Type, Version: node.Version, DisplayName: node.DisplayName,
			Description: node.Description, Category: node.Category,
			Unavailable: node.Unavailable, Trial: node.Trial,
			Trigger: node.Category == "Triggers", score: score, version: nodeVersion(item),
		}
		for _, credential := range node.Credentials {
			if !slices.Contains(match.Credentials, credential.Type) {
				match.Credentials = append(match.Credentials, credential.Type)
			}
		}
		// A type registered at several versions is one answer: its newest.
		if earlier, found := best[node.Type]; !found || match.version > earlier.version {
			best[node.Type] = match
		}
	}

	matches := make([]nodeMatch, 0, len(best))
	for _, match := range best {
		matches = append(matches, match)
	}
	sort.Slice(matches, func(left, right int) bool {
		if matches[left].score != matches[right].score {
			return matches[left].score > matches[right].score
		}
		if off := matches[left].Unavailable != ""; off != (matches[right].Unavailable != "") {
			return !off
		}

		return matches[left].Type < matches[right].Type
	})

	// A match far behind the best one is there for a word that came along, not
	// for what was asked.
	for index, match := range matches {
		if match.score*3 < matches[0].score {
			return matches[:index]
		}
	}

	return matches
}

func scoreNode(node catalogueNode, words []string) int {
	name := searchWords(node.DisplayName + " " + lastSegment(node.Type))
	aliases := searchWords(strings.Join(node.Codex.Aliases, " "))
	description := searchWords(node.Description)
	category := searchWords(node.Category)

	score := 0
	for _, word := range words {
		switch {
		case slices.Contains(name, word):
			score += 12
		case slices.Contains(aliases, word):
			score += 8
		case len(word) >= 4 && containsPrefix(name, word):
			score += 6
		case slices.Contains(category, word):
			score += 4
		case slices.Contains(description, word):
			score += 3
		case len(word) >= 4 && (containsPrefix(aliases, word) || containsPrefix(description, word)):
			score += 2
		}
	}
	if len(words) == 0 {
		return 0
	}
	// A tool form is for an AI Agent node to call. The node itself is what most
	// queries want, so it comes first when both answer them equally.
	if score > 1 && strings.HasSuffix(node.Type, "Tool") {
		score--
	}
	// The name in full is the node that was asked for, whatever else is in the
	// query: "schedule" is the Schedule node before every node that mentions one.
	if strings.EqualFold(strings.Join(words, " "), node.DisplayName) || strings.EqualFold(words[0], lastSegment(node.Type)) && len(words) == 1 {
		score += 20
	}

	return score
}

func containsPrefix(words []string, prefix string) bool {
	return slices.ContainsFunc(words, func(word string) bool { return strings.HasPrefix(word, prefix) })
}

// searchStopWords carry no meaning in a query for a node.
var searchStopWords = []string{"a", "an", "and", "at", "by", "for", "from", "in", "into", "is", "it", "node", "of", "on", "or", "that", "the", "to", "with"}

// searchWords splits text into lower-case words, a camel-case name at its
// humps, with a plural read as its singular.
func searchWords(text string) []string {
	var spaced strings.Builder
	previous := ' '
	for _, letter := range text {
		if unicode.IsUpper(letter) && unicode.IsLower(previous) {
			spaced.WriteRune(' ')
		}
		spaced.WriteRune(letter)
		previous = letter
	}

	words := make([]string, 0, 8)
	for _, word := range strings.FieldsFunc(strings.ToLower(spaced.String()), func(letter rune) bool {
		return !unicode.IsLetter(letter) && !unicode.IsDigit(letter)
	}) {
		if len(word) > 4 && strings.HasSuffix(word, "s") && !strings.HasSuffix(word, "ss") {
			word = strings.TrimSuffix(word, "s")
		}
		if !slices.Contains(searchStopWords, word) && !slices.Contains(words, word) {
			words = append(words, word)
		}
	}

	return words
}
