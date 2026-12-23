package ai

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"unicode"
)

// SearchToolsName is the tool an agent with many tools finds them with.
const SearchToolsName = "search_tools"

const (
	// maxSearchResults is how many tools one search loads.
	maxSearchResults = 8
	// maxListedTools bounds the names in the search tool's own description:
	// past it the list costs what the definitions it stands for would have.
	maxListedTools = 150
)

// searchDefinition describes the search and names what it can find. Names are
// cheap and tell the model what is worth searching for; it is the argument
// schemas and descriptions of tools a run never uses that fill a prompt.
func searchDefinition(names []string) ToolDefinition {
	listed := names
	more := ""
	if len(listed) > maxListedTools {
		more = fmt.Sprintf(" and %d more", len(listed)-maxListedTools)
		listed = listed[:maxListedTools]
	}
	return ToolDefinition{
		Name: SearchToolsName,
		Description: "Find and load tools. Most of your tools are not loaded yet: search for what you need to do, or for a tool's name, " +
			"and the tools that match can be called from your next step on. Available tools: " + strings.Join(listed, ", ") + more + ".",
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"query": map[string]any{"type": "string", "description": "What the tool should do, or tool names, in a few words."},
			},
			"required": []string{"query"},
		},
	}
}

// searchQuery reads the query of a search call.
func searchQuery(arguments json.RawMessage) (string, error) {
	var payload struct {
		Query string `json:"query"`
	}
	if err := json.Unmarshal(arguments, &payload); err != nil {
		return "", fmt.Errorf("the search could not be read: %w", err)
	}
	if strings.TrimSpace(payload.Query) == "" {
		return "", fmt.Errorf("the search has no query")
	}
	return payload.Query, nil
}

// matchTools returns the names of the tools that best match a query, best
// first. A word in a tool's name counts for more than one in its description
// or its arguments, and a word few tools have for more than one they all share.
func matchTools(definitions []ToolDefinition, query string) []string {
	wanted := words(query)
	if len(wanted) == 0 {
		return nil
	}
	type indexed struct {
		name        map[string]bool
		description map[string]bool
	}
	index := make([]indexed, len(definitions))
	for position, definition := range definitions {
		index[position] = indexed{
			name:        wordSet(definition.Name),
			description: wordSet(definition.Description + " " + strings.Join(parameterNames(definition.Parameters), " ")),
		}
	}
	scores := make([]float64, len(definitions))
	for _, word := range wanted {
		holders := 0
		for _, tool := range index {
			if holds(tool.name, word) || holds(tool.description, word) {
				holders++
			}
		}
		if holders == 0 {
			continue
		}
		rarity := 1 + float64(len(definitions)-holders)/float64(len(definitions))
		for position, tool := range index {
			switch {
			case holds(tool.name, word):
				scores[position] += 3 * rarity
			case holds(tool.description, word):
				scores[position] += rarity
			}
		}
	}
	lowered := strings.ToLower(query)
	order := make([]int, 0, len(definitions))
	for position, definition := range definitions {
		// A tool asked for by its own name always comes first.
		if name := strings.ToLower(definition.Name); name != "" && strings.Contains(lowered, name) {
			scores[position] += 100
		}
		if scores[position] > 0 {
			order = append(order, position)
		}
	}
	sort.SliceStable(order, func(left, right int) bool { return scores[order[left]] > scores[order[right]] })
	if len(order) > maxSearchResults {
		order = order[:maxSearchResults]
	}
	names := make([]string, 0, len(order))
	for _, position := range order {
		names = append(names, definitions[position].Name)
	}
	return names
}

// searchObservation tells the model what a search loaded.
func searchObservation(query string, found []string, definitions map[string]ToolDefinition) string {
	if len(found) == 0 {
		return fmt.Sprintf("No tool matches %q. Search with other words, or with a name from the list of available tools.", query)
	}
	var text strings.Builder
	text.WriteString("Loaded. You can call these now:")
	for _, name := range found {
		text.WriteString("\n- " + name)
		if description := strings.TrimSpace(definitions[name].Description); description != "" {
			text.WriteString(": " + cutText(description, 300))
		}
	}
	return text.String()
}

func parameterNames(schema map[string]any) []string {
	properties, _ := schema["properties"].(map[string]any)
	names := make([]string, 0, len(properties))
	for name := range properties {
		names = append(names, name)
	}
	return names
}

func wordSet(text string) map[string]bool {
	set := map[string]bool{}
	for _, word := range words(text) {
		set[word] = true
	}
	return set
}

// holds reports whether a set has a word, or one that begins with it or that
// it begins with: "invoice" finds "invoices", and "emails" finds "email".
func holds(set map[string]bool, word string) bool {
	if set[word] {
		return true
	}
	if len(word) < 4 {
		return false
	}
	for candidate := range set {
		if strings.HasPrefix(candidate, word) || (len(candidate) >= 4 && strings.HasPrefix(word, candidate)) {
			return true
		}
	}
	return false
}

// words splits text into lower-case words, taking snake_case and camelCase
// names apart.
func words(text string) []string {
	var out []string
	var word []rune
	flush := func() {
		if len(word) > 0 {
			out = append(out, strings.ToLower(string(word)))
			word = word[:0]
		}
	}
	previousLower := false
	for _, character := range text {
		switch {
		case unicode.IsLetter(character) || unicode.IsDigit(character):
			if unicode.IsUpper(character) && previousLower {
				flush()
			}
			word = append(word, character)
			previousLower = unicode.IsLower(character) || unicode.IsDigit(character)
		default:
			flush()
			previousLower = false
		}
	}
	flush()
	return out
}
