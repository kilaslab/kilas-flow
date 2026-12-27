package jsrun

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"golang.org/x/net/idna"
)

// The parser of the WHATWG URL standard, for js/modules/url.js. net/url reads
// addresses by other rules. Quoted names in comments are the standard's.
func init() {
	// url.parse gives the parts of an address, or nothing for one that is not
	// valid.
	registerNative("url.parse", func(args []any) (any, error) {
		input, err := argString(args, 0, "the address")
		if err != nil {
			return nil, err
		}
		var base *webURL
		if text, ok := argument(args, 1).(string); ok {
			if base = parseURL(text, nil); base == nil {
				return nil, nil
			}
		}
		if url := parseURL(input, base); url != nil {
			return url.parts(), nil
		}
		return nil, nil
	})
	// url.set gives the parts of an address after one of them was set.
	registerNative("url.set", func(args []any) (any, error) {
		href, err := argString(args, 0, "the address")
		if err != nil {
			return nil, err
		}
		name, err := argString(args, 1, "the part")
		if err != nil {
			return nil, err
		}
		value, err := argString(args, 2, "the value")
		if err != nil {
			return nil, err
		}
		url := parseURL(href, nil)
		if url == nil {
			return nil, typeError("Invalid URL %q", href)
		}
		url.set(name, value)
		return url.parts(), nil
	})
	// A query is a list of name, value, name, value.
	registerNative("url.query", func(args []any) (any, error) {
		query, err := argString(args, 0, "the query")
		if err != nil {
			return nil, err
		}
		var fields []string
		for part := range strings.SplitSeq(query, "&") {
			if part != "" {
				name, value, _ := strings.Cut(part, "=")
				fields = append(fields, formDecoded(name), formDecoded(value))
			}
		}
		return fields, nil
	})
	registerNative("url.writeQuery", func(args []any) (any, error) {
		fields, _ := argument(args, 0).([]any)
		var out strings.Builder
		for index := range fields {
			text, err := argString(fields, index, "a name or value")
			if err != nil {
				return nil, err
			}
			if index > 0 {
				out.WriteByte("&="[index%2])
			}
			writeForm(&out, text)
		}
		return out.String(), nil
	})
}

// webURL is the standard's "URL record".
type webURL struct {
	protocol           string // with its colon
	username, password string
	host, port         string
	path, query, hash  string
	// An address may have a host, a query or a hash that is empty, which is
	// not the same as having none.
	hasHost, hasQuery, hasHash bool
	// opaque says that path is not made of segments, as in mailto:a@b.
	opaque bool
}

// specialPorts are the "special schemes" with their ports.
var specialPorts = map[string]string{"http:": "80", "https:": "443", "ws:": "80", "wss:": "443", "ftp:": "21", "file:": ""}

func (u *webURL) special() bool {
	_, special := specialPorts[u.protocol]
	return special
}

func (u *webURL) file() bool { return u.protocol == "file:" }

// slashes counts the slashes text starts with; a backslash is one in a special
// address.
func (u *webURL) slashes(text string) int {
	if u.special() {
		return len(text) - len(strings.TrimLeft(text, "/\\"))
	}
	return len(text) - len(strings.TrimLeft(text, "/"))
}

// scheme splits off a scheme, in small letters and with its colon. ok is false
// when text starts with none.
func scheme(text string) (protocol, rest string, ok bool) {
	at := strings.IndexByte(text, ':')
	if at < 1 {
		return "", text, false
	}
	for index := range at {
		c := text[index] | 0x20
		if letter := c >= 'a' && c <= 'z'; !letter && (index == 0 || !strings.Contains("0123456789+-.", text[index:index+1])) {
			return "", text, false
		}
	}
	return strings.ToLower(text[:at+1]), text[at+1:], true
}

var lineBreaks = strings.NewReplacer("\t", "", "\n", "", "\r", "")

func parseURL(input string, base *webURL) *webURL {
	input = lineBreaks.Replace(strings.TrimFunc(input, func(r rune) bool { return r <= ' ' }))
	u := &webURL{}
	input, u.hash, u.hasHash = strings.Cut(input, "#")
	input, u.query, u.hasQuery = strings.Cut(input, "?")
	var rest string
	var absolute bool
	if u.protocol, rest, absolute = scheme(input); !absolute {
		if base == nil {
			return nil
		}
		u.protocol = base.protocol
	}
	special := u.special()
	u.hash = percentEncoded(u.hash, fragmentSet)
	u.query = percentEncoded(u.query, u.querySet())
	slashes := u.slashes(rest)
	relative := !absolute || special && base != nil && base.protocol == u.protocol && slashes < 2
	switch {
	case relative && base.opaque:
		if rest != "" || u.hasQuery || !u.hasHash {
			return nil
		}
		u.path, u.query, u.hasQuery, u.opaque = base.path, base.query, base.hasQuery, true
	case slashes >= 2 || special && !u.file() && !relative:
		// "authority state". After http: any number of slashes starts one.
		if !special || u.file() {
			slashes = 2
		}
		if !u.setAuthority(rest[slashes:]) {
			return nil
		}
	case !relative && u.file():
		u.hasHost = true
		u.setPath(rest)
	case !relative && slashes == 1:
		u.setPath(rest)
	case !relative:
		u.path, u.opaque = percentEncoded(rest, controlSet), true
	default: // "relative state"
		u.username, u.password = base.username, base.password
		u.host, u.hasHost, u.port = base.host, base.hasHost, base.port
		if slashes == 1 {
			u.setPath(rest)
		} else if rest == "" {
			u.path = base.path
			if !u.hasQuery {
				u.query, u.hasQuery = base.query, base.hasQuery
			}
		} else {
			segments := strings.Split(base.path, "/")
			if len(segments) > 0 {
				segments = segments[1:max(1, len(segments)-1)]
			}
			u.path = u.joined(rest, segments)
		}
	}
	return u
}

// setAuthority reads user, host and port, and the path after them.
func (u *webURL) setAuthority(text string) bool {
	ends := "/"
	if u.special() {
		ends = "/\\"
	}
	path := ""
	if end := strings.IndexAny(text, ends); end >= 0 {
		text, path = text[:end], text[end:]
	}
	if u.file() {
		if isDrive(text) {
			text, path = "", "/"+text+path
		}
		if u.hasHost = true; text != "" {
			if u.host = urlHost(text); u.host == "" {
				return false
			}
			if u.host == "localhost" {
				u.host = ""
			}
		}
		u.setPath(path)
		return true
	}
	if at := strings.LastIndexByte(text, '@'); at >= 0 {
		username, password, _ := strings.Cut(text[:at], ":")
		u.username, u.password = percentEncoded(username, userinfoSet), percentEncoded(password, userinfoSet)
		if text = text[at+1:]; text == "" {
			return false
		}
	}
	host, port, hasPort := cutPort(text)
	if strings.Trim(port, "0123456789") != "" || !validPort(port) || host == "" && hasPort || !u.setHost(host) {
		return false
	}
	u.setPort(port)
	u.setPath(path)
	return true
}

// cutPort splits "host:port", where an IPv6 address is in brackets.
func cutPort(text string) (host, port string, hasPort bool) {
	if end := strings.IndexByte(text, ']'); end >= 0 && text[0] == '[' {
		rest, ok := strings.CutPrefix(text[end+1:], ":")
		if !ok && rest != "" {
			return text, "", false
		}
		return text[:end+1], rest, ok
	}
	return strings.Cut(text, ":")
}

func validPort(digits string) bool {
	number, err := strconv.ParseUint(digits, 10, 64)
	return digits == "" || err == nil && number <= 65535
}

func (u *webURL) setPort(digits string) {
	if u.port = digits; digits == "" {
		return
	}
	if u.port = strings.TrimLeft(digits, "0"); u.port == "" {
		u.port = "0"
	}
	if u.port == specialPorts[u.protocol] {
		u.port = ""
	}
}

func (u *webURL) setHost(text string) bool {
	host := ""
	if u.special() || strings.HasPrefix(text, "[") {
		if host = urlHost(text); host == "" {
			return false
		}
	} else if strings.ContainsAny(text, "\x00\t\n\r #/:<>?@[\\]^|") {
		return false
	} else {
		host = percentEncoded(text, controlSet)
	}
	u.host, u.hasHost = host, true
	return true
}

func isDrive(text string) bool {
	return len(text) == 2 && text[0]|0x20 >= 'a' && text[0]|0x20 <= 'z' && (text[1] == ':' || text[1] == '|')
}

func (u *webURL) setPath(text string) {
	if u.path = ""; text == "" && !u.special() {
		return
	}
	if u.slashes(text) > 0 {
		text = text[1:]
	}
	u.path = u.joined(text, nil)
}

// joined goes on from segments with a path: "path state".
func (u *webURL) joined(text string, segments []string) string {
	if u.special() {
		text = strings.ReplaceAll(text, "\\", "/")
	}
	more := true
	for more {
		var segment string
		segment, text, more = strings.Cut(text, "/")
		dots := segment
		if strings.Contains(dots, "%") {
			dots = strings.ReplaceAll(strings.ReplaceAll(dots, "%2e", "."), "%2E", ".")
		}
		switch {
		case dots == "..":
			if count := len(segments); count > 0 && !(u.file() && count == 1 && isDrive(segments[0])) {
				segments = segments[:count-1]
			}
			if !more {
				segments = append(segments, "")
			}
		case dots == ".":
			if !more {
				segments = append(segments, "")
			}
		default:
			if u.file() && len(segments) == 0 && isDrive(segment) {
				segment = segment[:1] + ":"
			}
			segments = append(segments, percentEncoded(segment, pathSet))
		}
	}
	return "/" + strings.Join(segments, "/")
}

func (u *webURL) querySet() string {
	if u.special() {
		return specialQuerySet
	}
	return querySet
}

func (u *webURL) set(name, value string) {
	if name != "username" && name != "password" {
		value = lineBreaks.Replace(value)
	}
	// No host, or one that may have neither a user nor a port.
	bare := u.host == "" || u.file()
	switch name {
	case "protocol":
		next := webURL{}
		var ok bool
		if next.protocol, _, ok = scheme(value + ":"); !ok || next.special() != u.special() ||
			next.file() && (u.username+u.password+u.port != "") || u.file() && u.host == "" {
			return
		}
		u.protocol = next.protocol
		u.setPort(u.port)
	case "username":
		if !bare {
			u.username = percentEncoded(value, userinfoSet)
		}
	case "password":
		if !bare {
			u.password = percentEncoded(value, userinfoSet)
		}
	case "host", "hostname":
		ends := "/?#"
		if u.special() {
			ends = "/\\?#"
		}
		if end := strings.IndexAny(value, ends); end >= 0 {
			value = value[:end]
		}
		host, port, hasPort := cutPort(value)
		if u.opaque || name == "hostname" && hasPort || host == "" && (hasPort || u.username+u.password+u.port != "") || !u.setHost(host) {
			return
		}
		if port = leadingDigits(port); name == "host" && port != "" && validPort(port) {
			u.setPort(port)
		}
	case "port":
		if digits := leadingDigits(value); !bare && (value == "" || digits != "" && validPort(digits)) {
			u.setPort(digits)
		}
	case "pathname":
		if !u.opaque {
			u.setPath(value)
		}
	case "search":
		u.hasQuery = value != ""
		u.query = percentEncoded(strings.TrimPrefix(value, "?"), u.querySet())
	case "hash":
		u.hasHash = value != ""
		u.hash = percentEncoded(strings.TrimPrefix(value, "#"), fragmentSet)
	}
}

func leadingDigits(text string) string {
	return text[:len(text)-len(strings.TrimLeft(text, "0123456789"))]
}

// parts are what url.js reads, in the order of its list.
func (u *webURL) parts() []string {
	host := u.host
	if u.port != "" {
		host += ":" + u.port
	}
	var href strings.Builder
	href.WriteString(u.protocol)
	if u.hasHost {
		href.WriteString("//")
		if u.username != "" || u.password != "" {
			href.WriteString(u.username)
			if u.password != "" {
				href.WriteString(":" + u.password)
			}
			href.WriteByte('@')
		}
		href.WriteString(host)
	} else if !u.opaque && strings.HasPrefix(u.path, "//") {
		href.WriteString("/.")
	}
	href.WriteString(u.path)
	search, hash := "", ""
	if u.hasQuery {
		search = "?" + u.query
	}
	if u.hasHash {
		hash = "#" + u.hash
	}
	href.WriteString(search + hash)
	origin := "null"
	if u.special() && !u.file() {
		origin = u.protocol + "//" + host
	}
	if search == "?" {
		search = ""
	}
	if hash == "#" {
		hash = ""
	}
	return []string{href.String(), origin, u.protocol, u.username, u.password, host, u.host, u.port, u.path, search, hash}
}

// Each set names the ASCII to encode, beside the control characters. What is
// not ASCII always is encoded.
const (
	controlSet      = ""
	fragmentSet     = " \"<>`"
	querySet        = " \"#<>"
	specialQuerySet = " \"#'<>"
	pathSet         = " \"#<>?`{}"
	userinfoSet     = " \"#/:;<=>?@[\\]^`{|}"
)

const upperHex = "0123456789ABCDEF"

func percentEncoded(text, set string) string {
	encoded := func(c byte) bool { return c < ' ' || c >= 0x7f || strings.IndexByte(set, c) >= 0 }
	from := 0
	for from < len(text) && !encoded(text[from]) {
		from++
	}
	if from == len(text) {
		return text
	}
	out := make([]byte, 0, len(text)+16)
	out = append(out, text[:from]...)
	for index := from; index < len(text); index++ {
		if c := text[index]; encoded(c) {
			out = append(out, '%', upperHex[c>>4], upperHex[c&15])
		} else {
			out = append(out, c)
		}
	}
	return string(out)
}

// writeForm writes text the way a form's data is written.
func writeForm(out *strings.Builder, text string) {
	for index := range len(text) {
		switch c := text[index]; {
		case c == ' ':
			out.WriteByte('+')
		case c|0x20 >= 'a' && c|0x20 <= 'z', c >= '0' && c <= '9', strings.IndexByte("*-._", c) >= 0:
			out.WriteByte(c)
		default:
			out.Write([]byte{'%', upperHex[c>>4], upperHex[c&15]})
		}
	}
}

func formDecoded(text string) string {
	return percentDecoded(strings.ReplaceAll(text, "+", " "))
}

// maxHostBytes bounds the work on a host. A name in the DNS has 253 at most.
const maxHostBytes = 4096

// urlNames turns a name into its ASCII form ("domain to ASCII"), which is
// lenient about length, hyphens and what the DNS allows.
var urlNames = idna.New(idna.MapForLookup(), idna.Transitional(false), idna.StrictDomainName(false),
	idna.CheckHyphens(false), idna.CheckJoiners(true), idna.BidiRule(), idna.VerifyDNSLength(false))

// urlHost is a host in its one spelling, or "" for one that is not valid.
func urlHost(text string) string {
	if len(text) > maxHostBytes {
		return ""
	}
	if inner, ok := strings.CutPrefix(text, "["); ok {
		inner, ok = strings.CutSuffix(inner, "]")
		if !ok {
			return ""
		}
		return urlIPv6(inner)
	}
	if ordinaryName(text) {
		return strings.ToLower(text)
	}
	name, err := urlNames.ToASCII(percentDecoded(text))
	if err != nil || name == "" || strings.ContainsFunc(name, func(r rune) bool {
		return r <= ' ' || r >= 0x7f || strings.ContainsRune("#/:<>?@[\\]^|%", r)
	}) {
		return ""
	}
	labels := strings.Split(name, ".")
	if len(labels) > 1 && labels[len(labels)-1] == "" {
		labels = labels[:len(labels)-1]
	}
	last := labels[len(labels)-1]
	if _, ok := urlNumber(last); !ok && (last == "" || strings.Trim(last, "0123456789") != "") {
		return name
	}
	return urlIPv4(labels)
}

// ordinaryName says that a name needs no more than small letters: it is ASCII,
// holds no label that is encoded, and does not end like a number.
func ordinaryName(name string) bool {
	last := name[strings.LastIndexByte(name, '.')+1:]
	if last == "" || last[0]|0x20 < 'a' || last[0]|0x20 > 'z' || strings.Contains(strings.ToLower(name), "xn--") {
		return false
	}
	for index := range len(name) {
		if c := name[index]; (c|0x20 < 'a' || c|0x20 > 'z') && (c < '0' || c > '9') && c != '.' && c != '-' {
			return false
		}
	}
	return true
}

// urlIPv4 is the address that one to four numbers stand for: the last one
// fills the bytes the others leave.
func urlIPv4(labels []string) string {
	if len(labels) > 4 {
		return ""
	}
	var address uint64
	for index, label := range labels {
		number, ok := urlNumber(label)
		size := uint64(1)
		if index == len(labels)-1 {
			size = uint64(5 - len(labels))
		}
		if !ok || number >= 1<<(8*size) {
			return ""
		}
		address = address<<(8*size) | number
	}
	return fmt.Sprintf("%d.%d.%d.%d", address>>24, address>>16&255, address>>8&255, address&255)
}

// urlIPv6 is an IPv6 address in brackets, with its longest run of zeros left
// out. The last two of its eight groups may be written as an IPv4 address.
func urlIPv6(text string) string {
	head, tail, gap := strings.Cut(text, "::")
	var groups []uint64
	read := func(part string, last bool) bool {
		if part == "" {
			return true
		}
		fields := strings.Split(part, ":")
		for index, field := range fields {
			if four := strings.Split(field, "."); len(four) == 4 && last && index == len(fields)-1 {
				for at := 0; at < 4; at += 2 {
					high, err1 := strconv.ParseUint(four[at], 10, 8)
					low, err2 := strconv.ParseUint(four[at+1], 10, 8)
					if err1 != nil || err2 != nil || strconv.FormatUint(high, 10) != four[at] || strconv.FormatUint(low, 10) != four[at+1] {
						return false
					}
					groups = append(groups, high<<8|low)
				}
				continue
			}
			group, err := strconv.ParseUint(field, 16, 16)
			if err != nil || len(field) > 4 {
				return false
			}
			groups = append(groups, group)
		}
		return true
	}
	if !read(head, !gap) {
		return ""
	}
	before := len(groups)
	if !read(tail, true) || len(groups) > 8 || (len(groups) == 8) == gap {
		return ""
	}
	if gap {
		groups = slices.Insert(groups, before, make([]uint64, 8-len(groups))...)
	}
	from, length := 0, 1 // one zero alone is written
	for start := 0; start < 8; start++ {
		end := start
		for end < 8 && groups[end] == 0 {
			end++
		}
		if end-start > length {
			from, length = start, end-start
		}
	}
	out := "["
	for index := 0; index < 8; index++ {
		if length > 1 && index == from {
			out += "::"
			index += length - 1
			continue
		}
		if index > 0 && !strings.HasSuffix(out, "::") {
			out += ":"
		}
		out += strconv.FormatUint(groups[index], 16)
	}
	return out + "]"
}

// urlNumber reads a part of an IPv4 address: decimal, 0x… or 0… (octal). One
// too large for any address is read as the largest number.
func urlNumber(text string) (uint64, bool) {
	base := 10
	if hex, ok := strings.CutPrefix(text, "0x"); ok {
		if hex == "" {
			return 0, true
		}
		text, base = hex, 16
	} else if len(text) > 1 && text[0] == '0' {
		text, base = text[1:], 8
	}
	if strings.ContainsAny(text, "+-_") {
		return 0, false
	}
	number, err := strconv.ParseUint(text, base, 64)
	return number, err == nil || strings.Contains(err.Error(), strconv.ErrRange.Error())
}

func percentDecoded(text string) string {
	if !strings.Contains(text, "%") {
		return text
	}
	var out strings.Builder
	for index := 0; index < len(text); index++ {
		if text[index] == '%' && index+2 < len(text) {
			if value, err := strconv.ParseUint(text[index+1:index+3], 16, 8); err == nil {
				out.WriteByte(byte(value))
				index += 2
				continue
			}
		}
		out.WriteByte(text[index])
	}
	return decodeUTF8WHATWG([]byte(out.String()))
}
