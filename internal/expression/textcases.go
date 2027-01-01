package expression

import (
	"fmt"
	"math"
	"net/netip"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"

	"github.com/kilaslab/kilas-flow/internal/jsmath"
)

// The functions n8n adds to a text: its case, what kind of text it is, and the
// text without its markup. They are written from n8n's documentation.

var (
	// smallWords stay as they are inside a title.
	smallWords  = regexp.MustCompile(`^(?:a|an|and|as|at|because|but|by|en|for|if|in|neither|nor|of|on|only|or|over|per|so|some|than|that|the|to|up|upon|v|versus|via|vs|when|with|without|yet)\.?$`)
	wholeEmail  = regexp.MustCompile(`^[\t\r\n]*[A-Za-z0-9!#$%&'*+/=?^_{|}~` + "`" + `-]+(?:\.[A-Za-z0-9!#$%&'*+/=?^_{|}~` + "`" + `-]+)*@([A-Za-z0-9](?:[A-Za-z0-9-]*[A-Za-z0-9])?(?:\.[A-Za-z0-9](?:[A-Za-z0-9-]*[A-Za-z0-9])?)*\.[A-Za-z]{2,})[\t\r\n]*$`)
	wholeDomain = regexp.MustCompile(`^(?:[\p{L}\p{N}](?:[\p{L}\p{N}-]*[\p{L}\p{N}])?\.)+\p{L}[\p{L}\p{N}-]+(?::\d+)?(?:/\S*)?$|^(?:localhost|\d{1,3}(?:\.\d{1,3}){3})(?::\d+)?(?:/\S*)?$`)
	urlHost     = regexp.MustCompile(`^(?i:(?:https?|ftp)://)?(?:[^\s/?#@]*@)?([^\s/?#:@]+)(?::\d+)?(?:[/?#]\S*)?$`)
)

// maxDomain is longer than a domain or an email address can be.
const maxDomain = 1000

// letters is a method that goes through a text one character at a time.
func letters(name string, change func(text string) string) func(*evaluator, any, []any) (any, error) {
	return stringMethod(name, func(e *evaluator, text string, _ []any) (any, error) {
		if err := e.scan(3*len(text), convertRate); err != nil {
			return nil, err
		}
		// Twice, as the text is built piece by piece.
		if err := e.holdText(2 * len(text)); err != nil {
			return nil, err
		}
		changed := change(text)
		return changed, e.hold(max(len(changed)-2*len(text), 0))
	})
}

func registerTextCases() {
	registerE("toTitleCase", fixed(0), letters("toTitleCase", titleCase))
	registerE("toSentenceCase", fixed(0), letters("toSentenceCase", sentenceCase))
	registerE("toSnakeCase", fixed(0), letters("toSnakeCase", snakeCase))
	registerE("toCamelCase", fixed(0), letters("toCamelCase", camelCase))
	registerE("replaceSpecialChars", fixed(0), stringMethod("replaceSpecialChars", func(e *evaluator, text string, args []any) (any, error) {
		// Each letter is looked up, and taken apart where it is not in the table.
		if err := e.scan(len(text), convertRate/8); err != nil {
			return nil, err
		}
		return letters("replaceSpecialChars", plainLetters)(e, text, args)
	}))
	registerE("removeMarkdown", fixed(0), stringMethod("removeMarkdown", func(e *evaluator, text string, _ []any) (any, error) {
		if err := e.scan(len(text)*len(markdownMarks), patternRate); err != nil {
			return nil, err
		}
		if err := e.holdText(2 * len(text)); err != nil {
			return nil, err
		}
		for _, mark := range markdownMarks {
			if strings.Contains(text, mark.has) {
				text = mark.pattern.ReplaceAllString(text, mark.with)
			}
		}
		return text, nil
	}))

	is := func(name string, answer func(text string) bool) {
		registerE(name, fixed(0), stringMethod(name, func(e *evaluator, text string, _ []any) (any, error) {
			return answer(text), e.scan(len(text), patternRate)
		}))
	}
	is("isEmail", func(text string) bool { return len(text) <= maxDomain && wholeEmail.MatchString(text) })
	is("isDomain", func(text string) bool { return len(text) <= maxDomain && wholeDomain.MatchString(text) })
	is("isUrl", func(text string) bool {
		address, ok := webAddress(text)
		return ok && slices.Contains([]string{"http", "https", "ftp"}, address.Scheme) && wholeDomain.MatchString(address.Hostname()) &&
			!strings.ContainsFunc(text, unicode.IsSpace)
	})
	registerE("extractUrlPath", fixed(0), stringMethod("extractUrlPath", func(e *evaluator, text string, _ []any) (any, error) {
		if err := e.scan(len(text), patternRate); err != nil {
			return nil, err
		}
		if err := e.holdText(3 * len(text)); err != nil {
			return nil, err
		}
		address, ok := webAddress(text)
		if !ok {
			return Undefined, nil
		}
		return pathOf(address), nil
	}))

	registerE("toInt", noneOrOne, readNumber("toInt", func(e *evaluator, text string, args []any) float64 {
		radix := 0
		if len(args) > 0 {
			radix = toInt32(args[0])
		}
		return parseIntText(text, radix)
	}, math.Round)) // A half goes away from zero there: -2.5 is -3.
	registerE("toFloat", fixed(0), readNumber("toFloat", func(_ *evaluator, text string, _ []any) float64 {
		if strings.Contains(text, ",") {
			// Is it 1,234 or 1,5?
			return math.NaN()
		}
		return parseFloatText(text)
	}, func(number float64) float64 { return number }))
	// Their older names.
	for name, same := range map[string]string{"toWholeNumber": "toInt", "toDecimalNumber": "toFloat"} {
		methods[name] = method{name: name, bounds: methods[same].bounds, withEval: methods[same].withEval}
	}
}

// readNumber is toInt or toFloat. What a text does not say is an error and not
// NaN, which is null by the time the next node reads it.
func readNumber(name string, read func(*evaluator, string, []any) float64, whole func(float64) float64) func(*evaluator, any, []any) (any, error) {
	return func(e *evaluator, receiver any, args []any) (any, error) {
		switch typed := receiver.(type) {
		case string:
			if err := e.scanNumbers(typed); err != nil {
				return nil, err
			}
			if number := read(e, typed, args); !math.IsNaN(number) {
				return number, nil
			}
		case float64, int, int64, bool:
			number, _ := toNumber(typed)
			return whole(number), nil
		}
		return nil, fmt.Errorf("%s() cannot read a number in %s", name, describeValue(receiver))
	}
}

// titleCase gives each word a capital, but for the small ones inside a title. A
// word with a capital of its own keeps its letters, such as iPhone or KTP.
func titleCase(text string) string {
	var made strings.Builder
	made.Grow(len(text))
	between := func(char rune) bool { return unicode.IsSpace(char) || strings.ContainsRune(":–—-", char) }
	for at := 0; at < len(text); {
		rest := text[at:]
		end := strings.IndexFunc(rest, between)
		if end == 0 {
			_, size := utf8.DecodeRuneInString(rest)
			made.WriteString(rest[:size])
			at += size
			continue
		}
		if end < 0 {
			end = len(rest)
		}
		word := rest[:end]
		last := at+end == len(text)
		if dot := strings.IndexByte(word, '.'); dot > 0 && dot < len(word)-1 || at > 0 && !last && smallWords.MatchString(word) || hasCapital(word) {
			// An address or a name such as node.js, or a small word.
			made.WriteString(word)
		} else {
			writeCapital(&made, word)
		}
		at += end
	}
	return made.String()
}

func hasCapital(word string) bool { return strings.IndexFunc(word, unicode.IsUpper) >= 0 }

// writeCapital writes a word with its first letter or digit a capital.
func writeCapital(made *strings.Builder, word string) {
	at := strings.IndexFunc(word, func(char rune) bool { return unicode.IsLetter(char) || unicode.IsDigit(char) })
	if at < 0 {
		made.WriteString(word)
		return
	}
	char, size := utf8.DecodeRuneInString(word[at:])
	made.WriteString(word[:at])
	made.WriteRune(unicode.ToUpper(char))
	made.WriteString(word[at+size:])
}

// sentenceCase gives the first letter of each sentence a capital, and no other.
func sentenceCase(text string) string {
	text = strings.ToLower(text)
	var made strings.Builder
	made.Grow(len(text))
	begins := true
	for _, char := range text {
		switch {
		case strings.ContainsRune(".!?", char):
			begins = true
		case !unicode.IsSpace(char):
			if begins {
				char = unicode.ToUpper(char)
			}
			begins = false
		}
		made.WriteRune(char)
	}
	return made.String()
}

// snakeCase is a text in small letters with a _ for each space and dash, and
// without its symbols.
func snakeCase(text string) string {
	var made strings.Builder
	made.Grow(len(text))
	for _, char := range strings.ToLower(text) {
		switch {
		case char == '-' || unicode.IsSpace(char):
			made.WriteByte('_')
		case char == '_' || unicode.IsLetter(char) || unicode.IsDigit(char) || unicode.IsMark(char):
			made.WriteRune(char)
		}
	}
	return made.String()
}

// camelCase joins the words of a text, each after the first with a capital. A
// capital after a small letter begins a word too, as in myName.
func camelCase(text string) string {
	var made strings.Builder
	made.Grow(len(text))
	begins, small := false, false
	for _, char := range text {
		if !unicode.IsLetter(char) && !unicode.IsDigit(char) && !unicode.IsMark(char) {
			begins, small = made.Len() > 0, false
			continue
		}
		if begins || small && unicode.IsUpper(char) {
			made.WriteRune(unicode.ToUpper(char))
		} else {
			made.WriteRune(unicode.ToLower(char))
		}
		begins, small = false, unicode.IsLower(char) || unicode.IsDigit(char)
	}
	return made.String()
}

// asciiLetters are the characters that are no letter with a mark, and are written
// another way in ASCII.
var asciiLetters = map[rune]string{
	'ß': "ss", 'ẞ': "SS", 'æ': "ae", 'Æ': "AE", 'œ': "oe", 'Œ': "OE", 'ø': "o", 'Ø': "O", 'đ': "d", 'Đ': "D", 'ð': "d", 'Ð': "D", 'þ': "th", 'Þ': "TH",
	'ł': "l", 'Ł': "L", 'ħ': "h", 'Ħ': "H", 'ı': "i", 'ŧ': "t", 'Ŧ': "T", 'ŋ': "n", 'Ŋ': "N", 'ĸ': "k", 'ſ': "s",
	'‘': "'", '’': "'", '‚': "'", '‛': "'", '“': `"`, '”': `"`, '„': `"`, '«': `"`, '»': `"`, '‹': "'", '›': "'",
	'‐': "-", '‑': "-", '‒': "-", '–': "-", '—': "-", '―': "-", '−': "-", '…': "...", '•': "*", '·': ".", '×': "x", '÷': "/",
	'©': "(c)", '®': "(r)", '™': "tm", '€': "EUR", '£': "GBP", '¥': "JPY", '¡': "!", '¿': "?",
}

// plainLetters is a text in the nearest letters of ASCII. What has none near, as
// Chinese or an emoji, stays.
func plainLetters(text string) string {
	if strings.IndexFunc(text, func(char rune) bool { return char >= utf8.RuneSelf }) < 0 {
		return text
	}
	var made strings.Builder
	made.Grow(len(text))
	for at := 0; at < len(text); {
		char, size := utf8.DecodeRuneInString(text[at:])
		written := text[at : at+size]
		at += size
		if char < utf8.RuneSelf {
			made.WriteByte(byte(char))
			continue
		}
		if plain, known := asciiLetters[char]; known {
			made.WriteString(plain)
			continue
		}
		if unicode.IsSpace(char) {
			made.WriteByte(' ')
			continue
		}
		if char >= 0x0300 && char <= 0x036F && at > size && text[at-size-1] < utf8.RuneSelf {
			// A mark that stands behind its letter.
			continue
		}
		if apart := norm.NFKD.String(written); apart != "" && apart[0] < utf8.RuneSelf {
			for _, piece := range apart {
				if piece < utf8.RuneSelf {
					made.WriteRune(piece)
				}
			}
			continue
		}
		made.WriteString(written)
	}
	return made.String()
}

// markdownMark is one kind of mark and what is left of it. A text without has
// has none of them.
type markdownMark struct {
	pattern   *regexp.Regexp
	with, has string
}

var markdownMarks = []markdownMark{
	{regexp.MustCompile("(?m)^[ \\t]*(?:```|~~~)[^\\n]*\\n?"), "", ""},
	{regexp.MustCompile(`<[^<>]*>`), "", "<"},
	{regexp.MustCompile(`(?m)^[ \t]*(?:={2,}|-{2,}|(?:\*[ \t]*){3,}|(?:_[ \t]*){3,})[ \t]*$`), "", ""},
	{regexp.MustCompile(`(?m)^[ \t]{0,3}(?:>[ \t]?)+`), "", ">"},
	{regexp.MustCompile(`(?m)^([ \t]*)(?:[*+-]|\d+\.)[ \t]+`), "$1", ""},
	{regexp.MustCompile(`(?m)^[ \t]{0,3}#{1,6}[ \t]+(.*?)[ \t]*#*[ \t]*$`), "$1", "#"},
	{regexp.MustCompile(`!\[([^\[\]]*)\](?:\([^()]*\)|\[[^\[\]]*\])`), "$1", "!["},
	{regexp.MustCompile(`\[([^\[\]]*)\](?:\([^()]*\)|\[[^\[\]]*\])`), "$1", "["},
	{regexp.MustCompile("`+([^`]+)`+"), "$1", "`"},
	{regexp.MustCompile(`\*\*\*([^\s*](?:[^*]*[^\s*])?)\*\*\*`), "$1", "***"},
	{regexp.MustCompile(`\*\*([^\s*](?:[^*]*[^\s*])?)\*\*`), "$1", "**"},
	{regexp.MustCompile(`\*([^\s*](?:[^*]*[^\s*])?)\*`), "$1", "*"},
	{regexp.MustCompile(`\b__([^\s_](?:[^_]*[^\s_])?)__\b`), "$1", "__"},
	{regexp.MustCompile(`\b_([^\s_](?:[^_]*[^\s_])?)_\b`), "$1", "_"},
	{regexp.MustCompile(`~~([^~]+)~~`), "$1", "~~"},
}

// maxAddress is longer than any address a browser opens.
const maxAddress = 100_000

// webAddress is a text read as `new URL(text)` reads one: it has to begin with
// its scheme.
func webAddress(text string) (*url.URL, bool) {
	text = strings.TrimFunc(text, func(char rune) bool { return char <= ' ' })
	if len(text) > maxAddress || !strings.Contains(text, ":") {
		return nil, false
	}
	// A browser leaves out the line breaks and takes a space for %20.
	text = strings.NewReplacer("\t", "", "\n", "", "\r", "").Replace(text)
	address, err := url.Parse(keptPercents(text))
	if err != nil || address.Scheme == "" {
		return nil, false
	}
	switch address.Scheme {
	case "http", "https", "ftp", "ws", "wss":
		if host := address.Hostname(); host == "" || strings.ContainsAny(host, " <>^|%") {
			return nil, false
		}
	}
	return address, true
}

// keptPercents writes a % that begins no escape as one. Go refuses it, and a
// browser keeps it.
func keptPercents(text string) string {
	if !strings.Contains(text, "%") {
		return text
	}
	var made strings.Builder
	for at := 0; at < len(text); at++ {
		made.WriteByte(text[at])
		if text[at] == '%' && (at+2 >= len(text) || !isDigitInRadix(text[at+1], 16) || !isDigitInRadix(text[at+2], 16)) {
			made.WriteString("25")
		}
	}
	return made.String()
}

// pathOf is the path of an address, without its `.` and `..`.
func pathOf(address *url.URL) string {
	if address.Opaque != "" {
		return address.Opaque
	}
	written := address.EscapedPath()
	if written == "" {
		if address.Host == "" {
			return ""
		}
		return "/"
	}
	if !strings.Contains(written, "/.") {
		return written
	}
	parts := strings.Split(written, "/")
	kept := append(make([]string, 0, len(parts)), parts[0])
	for index, part := range parts[1:] {
		last := index == len(parts)-2
		switch part {
		case ".":
			if last {
				kept = append(kept, "")
			}
		case "..":
			if len(kept) > 1 {
				kept = kept[:len(kept)-1]
			}
			if last {
				kept = append(kept, "")
			}
		default:
			kept = append(kept, part)
		}
	}
	return strings.Join(kept, "/")
}

// domainOf is the domain a text as a whole stands for: an email address's, or an
// address's.
func domainOf(text string) (string, bool) {
	text = strings.TrimSpace(text)
	if len(text) > maxAddress || strings.ContainsAny(text, " \t\r\n") {
		return "", false
	}
	if found := wholeEmail.FindStringSubmatch(strings.TrimPrefix(text, "mailto:")); found != nil {
		return found[1], true
	}
	if found := urlHost.FindStringSubmatch(text); found != nil {
		host := found[1]
		if _, err := netip.ParseAddr(host); err == nil || host == "localhost" || wholeDomain.MatchString(host) {
			return host, true
		}
	}
	return "", false
}
