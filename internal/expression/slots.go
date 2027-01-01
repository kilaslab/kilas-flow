package expression

import "strings"

// Slots are named places an author writes into a template's literal text,
// such as `{context}` in a chain's system prompt, that the node fills with a
// value of its own after the template's expressions are evaluated.
//
// A slot is only ever read from the text the author wrote around the
// expressions, never from what an expression returns. A value an expression
// reads out of an item is data, and data that happens to spell a slot's name
// stays that text: it can neither pull the node's value in a second time nor
// move it somewhere the author did not put it. A slot's value is written as
// is, once, and is not scanned again, so a filled value that spells a slot's
// name is not filled in turn.

// LiteralSlots reports which of the named slots the template's literal text
// writes, the text outside every `{{ … }}`. A template that is not an
// expression is all literal: pass expression false and nothing in it is
// split.
func LiteralSlots(template string, expression bool, names ...string) (map[string]bool, error) {
	found := make(map[string]bool, len(names))
	literals, err := literalRuns(template, expression)
	if err != nil {
		return nil, err
	}
	for _, literal := range literals {
		for _, name := range names {
			if strings.Contains(literal, name) {
				found[name] = true
			}
		}
	}
	return found, nil
}

// FillSlots renders a template as text with its slots filled: the literal
// text with each slot replaced by its value, and each expression evaluated
// and rendered as Evaluate renders one inside surrounding text. A template
// that is not an expression (expression false) is all literal and nothing in
// it is evaluated.
func FillSlots(template string, expression bool, slots map[string]string, ctx Context) (string, error) {
	pairs := make([]string, 0, 2*len(slots))
	for name, value := range slots {
		pairs = append(pairs, name, value)
	}
	replacer := strings.NewReplacer(pairs...)
	if !expression {
		return replacer.Replace(template), nil
	}
	segments, err := split(template)
	if err != nil {
		return "", err
	}
	all := newEvaluation(&ctx)
	defer func() { all.room.giveBack() }()
	defer all.leave()
	return all.render(segments, replacer.Replace)
}

// RewriteLiterals rewrites a template's literal text and keeps each `{{ … }}`
// byte for byte, so a rename of a placeholder never reaches into an
// expression's code. rewrite sees each literal run in order.
func RewriteLiterals(template string, rewrite func(literal string) string) (string, error) {
	segments, err := split(template)
	if err != nil {
		return "", err
	}
	var builder strings.Builder
	for _, segment := range segments {
		if segment.isExpression {
			builder.WriteString(segment.raw)
			continue
		}
		builder.WriteString(rewrite(segment.raw))
	}
	return builder.String(), nil
}

// Run is one piece of a template: literal text, or the body of a `{{ … }}`.
type Run struct {
	Text         string
	IsExpression bool
}

// Runs is a template in its pieces, split as Evaluate splits it, for a caller
// whose result depends on where in the text an expression stands.
func Runs(template string) ([]Run, error) {
	segments, err := split(template)
	if err != nil {
		return nil, err
	}
	runs := make([]Run, 0, len(segments))
	for _, segment := range segments {
		runs = append(runs, Run{Text: segment.text, IsExpression: segment.isExpression})
	}
	return runs, nil
}

func literalRuns(template string, expression bool) ([]string, error) {
	if !expression {
		return []string{template}, nil
	}
	segments, err := split(template)
	if err != nil {
		return nil, err
	}
	runs := make([]string, 0, len(segments))
	for _, segment := range segments {
		if !segment.isExpression {
			runs = append(runs, segment.text)
		}
	}
	return runs, nil
}
