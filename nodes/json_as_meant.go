package nodes

import (
	"encoding/json"
	"strings"
	"unicode/utf8"

	"github.com/kilaslab/kilas-flow/internal/expression"
)

// JSON that a person writes around expressions is often not quite JSON: an
// object is put in as `{{ $json.customer }}`, a message with a line break
// between quotes, a comma stays behind the last field. What was meant is clear
// each time, and only text that is no JSON as it stands is read this way.

// jsonAsMeant writes text that is no JSON again so that it may be: each
// expression's value as it has to look where it stands, and the text around
// them without the usual slips. written is the parameter the text came from.
func jsonAsMeant(text string, written any, scope expression.Context) (string, bool) {
	writer := &jsonWriter{}
	marker, _ := written.(map[string]any)
	template, isTemplate := marker["value"].(string)
	if !isTemplate || marker["mode"] != "expression" {
		writer.literal(text)
		return writer.done(), true
	}
	runs, err := expression.Runs(template)
	if err != nil {
		return "", false
	}
	if len(runs) == 1 {
		// The whole text is one value, such as a model's answer.
		writer.literal(text)
		return writer.done(), true
	}
	for _, run := range runs {
		if !run.IsExpression {
			writer.literal(run.Text)
			continue
		}
		body := "{{" + run.Text + "}}"
		value, err := expression.Evaluate(body, scope)
		if err != nil {
			return "", false
		}
		if _, isText := value.(string); !isText && writer.quote != 0 {
			// Inside quotes a list or a number reads as it does in any text.
			shown, err := expression.Evaluate(" "+body, scope)
			if err != nil {
				return "", false
			}
			shownText, _ := shown.(string)
			value = strings.TrimPrefix(shownText, " ")
		}
		if !writer.value(value) {
			return "", false
		}
	}
	return writer.done(), true
}

// jsonWriter collects JSON from text and values.
type jsonWriter struct {
	out []byte
	// quote is the quote that the text being read stands in, or 0.
	quote   byte
	escaped bool
}

// value writes an expression's value where the text is at.
func (writer *jsonWriter) value(value any) bool {
	encoded, err := json.Marshal(value)
	if err != nil {
		return false
	}
	writer.escaped = false
	text, isText := value.(string)
	switch {
	case writer.quote != 0 && json.Valid([]byte(`"`+text+`"`)):
		// Escaped already, by JSON.stringify or by hand.
		writer.out = append(writer.out, text...)
	case writer.quote != 0:
		writer.out = append(writer.out, encoded[1:len(encoded)-1]...)
	case isText && json.Valid([]byte(text)):
		writer.out = append(writer.out, text...)
	default:
		writer.out = append(writer.out, encoded...)
	}
	return true
}

// literal writes text as JSON: single quotes as double ones, a line break
// inside quotes escaped, a name without quotes quoted, no comma before a
// closing bracket, and no Markdown fence around it.
func (writer *jsonWriter) literal(text string) {
	if len(writer.out) == 0 {
		text = withoutFence(text)
	}
	for at := 0; at < len(text); at++ {
		char := text[at]
		if writer.quote != 0 {
			writer.quoted(char)
			continue
		}
		switch {
		case char == '"' || char == '\'':
			writer.quote = char
			writer.out = append(writer.out, '"')
		case char == '}' || char == ']':
			writer.dropComma()
			writer.out = append(writer.out, char)
		case nameStart(char):
			end := at
			for end < len(text) && (nameStart(text[end]) || text[end] >= '0' && text[end] <= '9') {
				end++
			}
			writer.word(text[at:end], strings.HasPrefix(strings.TrimLeft(text[end:], " \t\r\n"), ":"))
			at = end - 1
		default:
			writer.out = append(writer.out, char)
		}
	}
}

// quoted writes one byte of text that stands in quotes.
func (writer *jsonWriter) quoted(char byte) {
	switch {
	case writer.escaped:
		writer.escaped = false
		if char == '\'' {
			// JSON has no such escape; the backslash is taken back.
			writer.out = writer.out[:len(writer.out)-1]
		}
		writer.out = append(writer.out, char)
	case char == '\\':
		writer.escaped = true
		writer.out = append(writer.out, char)
	case char == writer.quote:
		writer.quote = 0
		writer.out = append(writer.out, '"')
	case char == '"':
		writer.out = append(writer.out, '\\', '"')
	case char < ' ':
		encoded, _ := json.Marshal(string(rune(char)))
		writer.out = append(writer.out, encoded[1:len(encoded)-1]...)
	default:
		writer.out = append(writer.out, char)
	}
}

// word writes a word outside quotes: a name, or one of JSON's own.
func (writer *jsonWriter) word(word string, isName bool) {
	switch {
	case isName:
		word = `"` + word + `"`
	case word == "undefined" || word == "None":
		word = "null"
	case word == "True" || word == "False":
		word = strings.ToLower(word)
	}
	writer.out = append(writer.out, word...)
}

// dropComma takes back a comma that nothing followed.
func (writer *jsonWriter) dropComma() {
	end := len(writer.out)
	for end > 0 && strings.IndexByte(" \t\r\n", writer.out[end-1]) >= 0 {
		end--
	}
	if end > 0 && writer.out[end-1] == ',' {
		writer.out = append(writer.out[:end-1], writer.out[end:]...)
	}
}

func (writer *jsonWriter) done() string { return strings.TrimSpace(string(writer.out)) }

func nameStart(char byte) bool {
	return char == '_' || char == '$' || char >= utf8.RuneSelf || char|0x20 >= 'a' && char|0x20 <= 'z'
}

// withoutFence is the text between the ``` lines a model puts around JSON.
func withoutFence(text string) string {
	trimmed := strings.TrimSpace(text)
	if !strings.HasPrefix(trimmed, "```") {
		return text
	}
	_, inside, _ := strings.Cut(trimmed, "\n")
	return strings.TrimSuffix(inside, "```")
}
