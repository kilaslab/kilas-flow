package nodes

import (
	"bytes"
	"strconv"
	"strings"
	"unicode/utf8"

	"golang.org/x/net/html"

	"github.com/kilaslab/kilas-flow/internal/runmemory"
)

// This file writes HTML as text a person can read, in the layout n8n's HTML node
// gives since its version 1.2: a blank line between paragraphs, a bullet before
// each entry of a list, a heading in capitals, and a link's address after it.

const (
	htmlTextWidth = 80
	// htmlTextNarrow is the least a line has when lists inside of lists take the
	// rest of it, and htmlTextInside how many of those are written as such: every
	// one adds its indent to each line.
	htmlTextNarrow = 20
	htmlTextInside = 30
)

// htmlTextBreaks are the elements that start a line of their own, with the line
// breaks before and after them. Between two elements it is the larger one.
var htmlTextBreaks = map[string][2]int{
	"article": {1, 1}, "aside": {1, 1}, "div": {1, 1}, "footer": {1, 1}, "form": {1, 1}, "header": {1, 1}, "main": {1, 1}, "nav": {1, 1}, "section": {1, 1},
	"p": {2, 2}, "pre": {2, 2}, "table": {2, 2}, "blockquote": {2, 2}, "ul": {2, 2}, "ol": {2, 2}, "hr": {2, 2},
	"h1": {3, 2}, "h2": {3, 2}, "h3": {3, 2}, "h4": {2, 2}, "h5": {2, 2}, "h6": {2, 2},
}

// htmlLayoutText is what is inside an element as text with its layout.
//
// The text can be many times as long as the page: every list inside a list puts
// its indent before each line. So its length is counted while it is made.
func htmlLayoutText(element *html.Node, memory *runmemory.Gatherer) (string, error) {
	block := htmlTextBlock{width: htmlTextWidth, room: &htmlTextRoom{memory: memory}}
	block.children(element)
	text := block.close()
	return text, block.room.err
}

// htmlTextRoom is the memory of one text, and why there is no more of it.
type htmlTextRoom struct {
	memory *runmemory.Gatherer
	err    error
}

// take counts text that is about to be written, and is false where there is no
// room for it.
func (room *htmlTextRoom) take(length int) bool {
	if room.err == nil {
		room.err = room.memory.Add(int64(length))
	}
	return room.err == nil
}

// htmlTextBlock is a piece of the text with lines of its own: all of it, or an
// entry of a list or a quote, whose lines get something in front.
type htmlTextBlock struct {
	text strings.Builder
	// word is what came since the last space, and column how long the line is
	// before it.
	word   strings.Builder
	column int
	width  int
	// breaks is how many line breaks the next word needs before it, and space
	// whether it needs a space.
	breaks int
	space  bool
	// inside is how many lists and quotes this one is in. capitals and asWritten
	// count the headings and the preformatted elements around what comes next.
	inside, capitals, asWritten int
	room                        *htmlTextRoom
}

func (block *htmlTextBlock) children(element *html.Node) {
	for child := element.FirstChild; child != nil && block.room.err == nil; child = child.NextSibling {
		block.node(child)
	}
}

func (block *htmlTextBlock) node(current *html.Node) {
	if current.Type == html.TextNode {
		text := current.Data
		if !block.room.take(len(text)) {
			return
		}
		if block.capitals > 0 {
			text = strings.ToUpper(text)
		}
		if block.asWritten > 0 {
			block.raw(text)
		} else {
			block.inline(text)
		}
		return
	}
	if current.Type != html.ElementNode {
		return
	}
	switch current.Data {
	case "script", "style", "noscript", "template":
		// Code, and not content.
		return
	case "br":
		if !block.room.take(1) {
			return
		}
		block.endWord()
		block.begin()
		block.text.WriteByte('\n')
		block.column, block.space = 0, false
		return
	case "img":
		source, alternative := htmlAttribute(current, "src"), htmlAttribute(current, "alt")
		if source != "" {
			source = "[" + source + "]"
		}
		block.inline(alternative)
		block.address(source, alternative != "")
		return
	case "a":
		address := strings.TrimPrefix(htmlAttribute(current, "href"), "mailto:")
		if address == "" || strings.HasPrefix(address, "#") {
			break
		}
		before := block.text.Len() + block.word.Len()
		block.children(current)
		if block.text.Len()+block.word.Len() == before {
			block.address(address, false)
		} else {
			block.address("["+address+"]", true)
		}
		return
	}

	breaks, isBlock := htmlTextBreaks[current.Data]
	if !isBlock {
		block.children(current)
		return
	}
	if parent := current.Parent; parent != nil && parent.Data == "li" && (current.Data == "ul" || current.Data == "ol") {
		breaks = [2]int{1, 1}
	}
	block.separate(breaks[0])
	switch current.Data {
	case "h1", "h2", "h3", "h4", "h5", "h6":
		block.capitals++
		block.children(current)
		block.capitals--
	case "pre":
		block.asWritten++
		block.children(current)
		block.asWritten--
	case "hr":
		if block.room.take(block.width) {
			block.lines(strings.Repeat("-", block.width))
		}
	case "blockquote":
		block.nested(current, "> ", "> ")
	case "ul", "ol":
		block.list(current)
	default:
		block.children(current)
	}
	block.separate(breaks[1])
}

// list writes the entries of a list, each on a line of its own. Numbers are as
// wide as the largest of them, so that the texts stand below each other.
func (block *htmlTextBlock) list(list *html.Node) {
	number, last := 1, 0
	if list.Data == "ol" {
		if start, err := strconv.ParseInt(strings.TrimSpace(htmlAttribute(list, "start")), 10, 32); err == nil {
			number = int(start)
		}
		last = number - 1
		for entry := list.FirstChild; entry != nil; entry = entry.NextSibling {
			if entry.Type == html.ElementNode && entry.Data == "li" {
				last++
			}
		}
	}
	width := max(len(strconv.Itoa(number)), len(strconv.Itoa(last)))
	for entry := list.FirstChild; entry != nil && block.room.err == nil; entry = entry.NextSibling {
		if entry.Type != html.ElementNode || entry.Data != "li" {
			block.node(entry)
			continue
		}
		mark := " * "
		if list.Data == "ol" {
			digits := strconv.Itoa(number)
			mark = " " + strings.Repeat(" ", max(width-len(digits), 0)) + digits + ". "
			number++
		}
		block.separate(1)
		block.nested(entry, mark, strings.Repeat(" ", len(mark)))
		block.separate(1)
	}
}

// nested writes what is inside an element with one text before its first line and
// another before the rest.
func (block *htmlTextBlock) nested(element *html.Node, first, rest string) {
	if block.inside >= htmlTextInside {
		block.children(element)
		return
	}
	inner := htmlTextBlock{
		width: max(block.width-len(first), htmlTextNarrow), inside: block.inside + 1, capitals: block.capitals, asWritten: block.asWritten, room: block.room,
	}
	inner.children(element)
	text := inner.close()
	if block.room.take(len(first) + len(text) + strings.Count(text, "\n")*len(rest)) {
		block.lines(first + strings.ReplaceAll(text, "\n", "\n"+rest))
	}
}

// inline writes text whose spaces and line breaks are all the same, and are one
// space between two words.
func (block *htmlTextBlock) inline(text string) {
	for text != "" {
		end := strings.IndexAny(text, " \t\r\n\f")
		if end != 0 {
			if end < 0 {
				end = len(text)
			}
			block.word.WriteString(text[:end])
			text = text[end:]
			continue
		}
		block.endWord()
		block.space = true
		text = strings.TrimLeft(text, " \t\r\n\f")
	}
}

// address writes where a link or a picture is, which no heading makes capital.
func (block *htmlTextBlock) address(address string, spaced bool) {
	if address == "" || !block.room.take(len(address)) {
		return
	}
	if spaced {
		block.endWord()
		block.space = true
	}
	block.word.WriteString(address)
}

// endWord puts the word on its line, or on the next one where it does not fit.
func (block *htmlTextBlock) endWord() {
	if block.word.Len() == 0 {
		return
	}
	word := block.word.String()
	block.word.Reset()
	block.begin()
	length := utf8.RuneCountInString(word)
	if block.space && block.column > 0 {
		if block.column+1+length > block.width {
			block.text.WriteByte('\n')
			block.column = 0
		} else {
			block.text.WriteByte(' ')
			block.column++
		}
	}
	block.text.WriteString(word)
	block.column += length
	block.space = false
}

// raw writes text as it stands, spaces and line breaks included.
func (block *htmlTextBlock) raw(text string) {
	block.endWord()
	block.begin()
	if block.space && block.column > 0 {
		block.text.WriteByte(' ')
	}
	block.space = false
	block.text.WriteString(text)
	block.column += utf8.RuneCountInString(text[strings.LastIndexByte(text, '\n')+1:])
}

// lines writes whole lines, such as an entry of a list.
func (block *htmlTextBlock) lines(text string) {
	block.begin()
	block.text.WriteString(text)
	block.column = utf8.RuneCountInString(text[strings.LastIndexByte(text, '\n')+1:])
}

// separate ends what came before with at least so many line breaks.
func (block *htmlTextBlock) separate(breaks int) {
	block.endWord()
	block.space = false
	block.breaks = max(block.breaks, breaks)
}

// begin writes the line breaks that are due. A text does not begin with any.
func (block *htmlTextBlock) begin() {
	if block.breaks > 0 && block.text.Len() > 0 {
		for range block.breaks {
			block.text.WriteByte('\n')
		}
		block.column = 0
	}
	block.breaks = 0
}

func (block *htmlTextBlock) close() string {
	block.endWord()
	return block.text.String()
}

func htmlAttribute(element *html.Node, name string) string {
	for _, attribute := range element.Attr {
		if attribute.Key == name {
			return attribute.Val
		}
	}
	return ""
}

// --- Markup ----------------------------------------------------------------------

// htmlVoid are the elements without an end tag.
var htmlVoid = map[string]bool{
	"area": true, "base": true, "br": true, "col": true, "embed": true, "hr": true, "img": true, "input": true, "keygen": true,
	"link": true, "meta": true, "param": true, "source": true, "track": true, "wbr": true,
}

// htmlRaw are the elements whose text is written as it stands.
var htmlRaw = map[string]bool{
	"iframe": true, "noembed": true, "noframes": true, "noscript": true, "plaintext": true, "script": true, "style": true, "xmp": true,
}

// What a browser writes for the characters of a text and of an attribute that
// mean something in HTML. html.Render replaces more of them.
var (
	htmlTextAsBrowsers      = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", "\u00a0", "&nbsp;")
	htmlAttributeAsBrowsers = strings.NewReplacer("&#39;", "'", "&#34;", "&quot;", "&lt;", "<", "&gt;", ">", "\u00a0", "&nbsp;")
)

// writeHTML writes a node as HTML has it: <br>, where html.Render writes <br/>.
// asBrowsers writes It's and not It&#39;s as well, which is the same page and
// another text.
func writeHTML(markup *bytes.Buffer, current *html.Node, asBrowsers bool) {
	isElement, parentRaw := current.Type == html.ElementNode, current.Parent != nil && htmlRaw[current.Parent.Data]
	if !isElement && (current.Type != html.TextNode || !asBrowsers || parentRaw) || isElement && htmlRaw[current.Data] {
		_ = html.Render(markup, current)
		return
	}
	if !isElement {
		markup.WriteString(htmlTextAsBrowsers.Replace(current.Data))
		return
	}
	attributes := func(tag string) string {
		if asBrowsers {
			return htmlAttributeAsBrowsers.Replace(tag)
		}
		return tag
	}
	// The tags come from the element without what is in it.
	var tags strings.Builder
	_ = html.Render(&tags, &html.Node{
		Type: current.Type, DataAtom: current.DataAtom, Data: current.Data, Namespace: current.Namespace, Attr: current.Attr,
	})
	if htmlVoid[current.Data] {
		markup.WriteString(attributes(strings.TrimSuffix(tags.String(), "/>")) + ">")
		return
	}
	end := "</" + current.Data + ">"
	markup.WriteString(attributes(strings.TrimSuffix(tags.String(), end)))
	if first := current.FirstChild; first != nil && first.Type == html.TextNode && strings.HasPrefix(first.Data, "\n") {
		switch current.Data {
		case "pre", "listing", "textarea":
			// The first line break there is not part of the text.
			markup.WriteByte('\n')
		}
	}
	for child := current.FirstChild; child != nil; child = child.NextSibling {
		writeHTML(markup, child, asBrowsers)
	}
	markup.WriteString(end)
}
