package n8n

import (
	"fmt"
	"strings"
)

// sentimentTypeN8N is n8n's Sentiment Analysis node.
const sentimentTypeN8N = "@n8n/n8n-nodes-langchain.sentimentAnalysis"

// trimSentimentTrailingBlanks drops the blank entries at the end of a
// Sentiment Analysis node's category list: "Positive, Neutral, Negative,".
//
// n8n splits the list on commas without dropping anything, so a trailing
// comma gives its analyser one more output, named by nothing, that an item
// reaches only if the model answers an empty category. This server's
// analyser refuses a blank category, since each is an output, so such a list
// would import as blocking over a stray comma. Where no wire leaves those
// blank outputs they carry nothing past the node, and dropping them changes
// only that an empty answer is no longer a category; that is reported as
// lossy.
//
// A blank entry with a wire on its output, and one in the middle of the list,
// are left for the refusal: the first carries a branch, and the second would
// move every output after it.
//
// Under continueErrorOutput n8n writes the error output in the slot just past
// the categories, blanks included, so that slot moves down with the list.
//
// It rewrites source in place, before anything reads its connections, and
// returns the note to report on each node it changed, keyed by node name.
func trimSentimentTrailingBlanks(source *Document) map[string]string {
	notes := map[string]string{}
	for index := range source.Nodes {
		node := &source.Nodes[index]
		if node.Type != sentimentTypeN8N {
			continue
		}
		options, _ := node.Parameters["options"].(map[string]any)
		text, isText := options["categories"].(string)
		if !isText || strings.HasPrefix(text, "=") {
			continue
		}
		entries := strings.Split(text, ",")
		kept := len(entries)
		for kept > 0 && strings.TrimSpace(entries[kept-1]) == "" {
			kept--
		}
		// Nothing trailing to drop, or nothing but blanks, which names no
		// category at all and is refused as such.
		if kept == len(entries) || kept == 0 {
			continue
		}
		slots := source.Connections[node.Name]["main"]
		if wiredBetween(slots, kept, len(entries)) {
			continue
		}
		if node.OnError == "continueErrorOutput" && len(slots) > len(entries) {
			moved := make([][]Target, 0, kept+len(slots)-len(entries))
			moved = append(moved, slots[:kept]...)
			moved = append(moved, slots[len(entries):]...)
			source.Connections[node.Name]["main"] = moved
		}
		options["categories"] = strings.Join(entries[:kept], ",")
		dropped := len(entries) - kept
		notes[node.Name] = fmt.Sprintf(
			"this analyser's category list ends in %d blank %s (a trailing comma), which gave it %s no wire leaves. "+
				"This server's analyser builds an output only for a named category, so %s dropped and the model is held "+
				"to the named categories; in n8n an empty answer went out on that unwired output and stopped there",
			dropped, plural(dropped, "entry", "entries"), plural(dropped, "an output", "outputs"), plural(dropped, "it was", "they were"))
	}
	return notes
}

// wiredBetween reports whether any of the slots from start up to end has a
// target.
func wiredBetween(slots [][]Target, start, end int) bool {
	for position := start; position < end && position < len(slots); position++ {
		if len(slots[position]) > 0 {
			return true
		}
	}
	return false
}

func plural(count int, one, many string) string {
	if count == 1 {
		return one
	}
	return many
}
