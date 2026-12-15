package datastore

import (
	"fmt"
	"mime"
	"net/http"
	"regexp"
	"strings"

	"github.com/kilaslab/kilas-flow/internal/fielderr"
)

// Media types of file columns (FEAT-27g2za). Three questions are answered
// here, each in one place:
//
//   - What type is this upload? The bytes decide whenever the sniffer
//     recognises them; the client's Content-Type only refines what the
//     sniffer cannot tell apart, and may never claim a type the sniffer
//     would have recognised. See ResolveFileType.
//   - Does a column accept it? An allow-list of exact types and type/*
//     ranges, where a range never admits active content. See AcceptsFileType.
//   - May it be served as itself? Never inline, and active content never
//     under its own type. See ServedFileType.

// MaxFileAcceptTypes bounds a file column's allow-list.
const MaxFileAcceptTypes = 50

// mediaRangePattern is one accept entry: type/subtype or type/*, in the
// token characters RFC 6838 allows, lower-cased first. "*/*" is accepted
// separately.
var mediaRangePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9!#$&^_.+-]{0,126}/(?:[a-z0-9][a-z0-9!#$&^_.+-]{0,126}|\*)$`)

// mediaAliases folds the spellings clients send for one type onto the one
// net/http's sniffer answers, so "image/jpg" from a phone and "image/jpeg"
// from the sniffer are the same type, in an accept list too.
var mediaAliases = map[string]string{
	"image/jpg":                    "image/jpeg",
	"image/pjpeg":                  "image/jpeg",
	"image/x-png":                  "image/png",
	"image/vnd.microsoft.icon":     "image/x-icon",
	"image/x-ms-bmp":               "image/bmp",
	"application/gzip":             "application/x-gzip",
	"application/x-zip-compressed": "application/zip",
	"application/x-pdf":            "application/pdf",
	"audio/wav":                    "audio/wave",
	"audio/x-wav":                  "audio/wave",
	"audio/mp3":                    "audio/mpeg",
	"application/x-rar":            "application/x-rar-compressed",
	"application/vnd.rar":          "application/x-rar-compressed",
}

// sniffableTypes are the types http.DetectContentType names from the bytes.
// A client claiming one of them for bytes the sniffer did not recognise as it
// is lying or mistaken, so the claim is not taken.
var sniffableTypes = map[string]bool{
	"text/html": true, "text/xml": true, "application/pdf": true, "application/postscript": true,
	"image/gif": true, "image/png": true, "image/jpeg": true, "image/bmp": true, "image/webp": true,
	"image/x-icon": true, "audio/wave": true, "audio/aiff": true, "audio/basic": true,
	"application/ogg": true, "audio/midi": true, "audio/mpeg": true, "video/avi": true,
	"video/webm": true, "video/mp4": true, "font/ttf": true, "font/otf": true,
	"font/collection": true, "font/woff": true, "font/woff2": true, "application/x-gzip": true,
	"application/zip": true, "application/x-rar-compressed": true, "application/wasm": true,
	"application/vnd.ms-fontobject": true,
}

// zipContainers are formats stored as a zip archive, which the sniffer can
// only call application/zip: an office document, an e-book, a Java archive.
var zipContainerPrefixes = []string{
	"application/vnd.openxmlformats-officedocument.",
	"application/vnd.oasis.opendocument.",
	"application/vnd.ms-excel.sheet.macroenabled",
	"application/vnd.ms-word.document.macroenabled",
	"application/vnd.ms-powerpoint.presentation.macroenabled",
	"application/epub+zip",
	"application/java-archive",
	"application/vnd.android.package-archive",
	"application/vnd.apple.keynote",
	"application/vnd.apple.pages",
	"application/vnd.apple.numbers",
	"application/vnd.google-earth.kmz",
}

// textualApplicationTypes are application/* types whose bytes are text, so
// the sniffer calls them text/plain.
var textualApplicationTypes = map[string]bool{
	"application/json": true, "application/xml": true, "application/javascript": true,
	"application/ecmascript": true, "application/x-javascript": true, "application/x-ndjson": true,
	"application/yaml": true, "application/x-yaml": true, "application/csv": true,
	"application/sql": true, "application/graphql": true, "application/x-sh": true,
	"application/toml": true, "application/rtf": true, "application/x-tex": true,
	"image/svg+xml": true,
}

// CanonicalMediaType lower-cases a media type, drops its parameters and folds
// a known alias, answering "" for text that is not a media type at all.
func CanonicalMediaType(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	parsed, _, err := mime.ParseMediaType(raw)
	if err != nil {
		return ""
	}
	parsed = strings.ToLower(parsed)
	if !mediaRangePattern.MatchString(parsed) || strings.HasSuffix(parsed, "/*") {
		return ""
	}
	if alias, ok := mediaAliases[parsed]; ok {
		return alias
	}
	return parsed
}

// textual reports whether a media type's bytes are text.
func textual(mediaType string) bool {
	if strings.HasPrefix(mediaType, "text/") || textualApplicationTypes[mediaType] {
		return true
	}
	return strings.HasSuffix(mediaType, "+json") || strings.HasSuffix(mediaType, "+xml")
}

// xmlFamily reports whether a media type is XML, which the sniffer calls
// text/xml when the bytes open with an XML declaration.
func xmlFamily(mediaType string) bool {
	return mediaType == "text/xml" || mediaType == "application/xml" || strings.HasSuffix(mediaType, "+xml")
}

// zipContainer reports whether a media type is a zip archive underneath.
func zipContainer(mediaType string) bool {
	for _, prefix := range zipContainerPrefixes {
		if strings.HasPrefix(mediaType, prefix) {
			return true
		}
	}
	return false
}

// ResolveFileType decides what an upload is from its first bytes (at most
// the 512 the sniffer reads) and the type its client claimed.
//
// The bytes decide whenever the sniffer recognises them: a PDF is a PDF
// whatever the client says, and a claim of image/png for bytes that are not a
// PNG is not taken. The claim is taken only where the sniffer cannot tell:
//
//   - for bytes it calls text, a claim of a text type (text/csv,
//     application/json, image/svg+xml...);
//   - for a zip archive, a claim of a format stored as one (a .docx);
//   - for an XML document, a claim of an XML type;
//   - for bytes it does not know, a claim of a type it would not have
//     recognised either and that is not text (a .xls, a .7z).
//
// Anything else answers the sniffer's own type, application/octet-stream
// included.
func ResolveFileType(claimed string, head []byte) string {
	sniffed := CanonicalMediaType(http.DetectContentType(head))
	claim := CanonicalMediaType(claimed)
	if claim == "" || claim == "application/octet-stream" || claim == sniffed {
		return sniffed
	}
	switch sniffed {
	case "application/octet-stream":
		if sniffableTypes[claim] || textual(claim) {
			return sniffed
		}
		return claim
	case "text/plain":
		if textual(claim) {
			return claim
		}
	case "application/zip":
		if zipContainer(claim) {
			return claim
		}
	case "text/xml":
		if xmlFamily(claim) {
			return claim
		}
	}
	return sniffed
}

// activeContent reports whether a browser could run script, or render a
// document that does, from content of this type: HTML, XML (SVG and XSLT
// included), JavaScript.
func activeContent(mediaType string) bool {
	switch mediaType {
	case "text/html", "application/xhtml+xml", "image/svg+xml", "text/xml", "application/xml",
		"text/javascript", "application/javascript", "application/ecmascript", "text/ecmascript",
		"application/x-javascript", "text/xsl", "application/x-shockwave-flash", "multipart/x-mixed-replace":
		return true
	}
	return strings.HasSuffix(mediaType, "+xml") || strings.Contains(mediaType, "script")
}

// ServedFileType is the Content-Type a download is answered with: the file's
// own type, except that active content is served as
// application/octet-stream. Downloads are always attachments, sent with
// nosniff, so this is the second wall rather than the first.
func ServedFileType(mediaType string) string {
	canonical := CanonicalMediaType(mediaType)
	if canonical == "" || activeContent(canonical) {
		return "application/octet-stream"
	}
	return canonical
}

// AcceptsFileType reports whether a file column's allow-list admits a type.
// An empty list admits every type. An exact entry admits that type; a range
// (image/*, */*) admits the types under it except active content, which a
// column admits only by naming it: "image/*" is the photos a form asks for,
// not an SVG carrying script.
func AcceptsFileType(accept []string, mediaType string) bool {
	if len(accept) == 0 {
		return true
	}
	mediaType = CanonicalMediaType(mediaType)
	if mediaType == "" {
		mediaType = "application/octet-stream"
	}
	for _, entry := range accept {
		if entry == mediaType {
			return true
		}
		if activeContent(mediaType) {
			continue
		}
		if entry == "*/*" {
			return true
		}
		if prefix, ok := strings.CutSuffix(entry, "/*"); ok && strings.HasPrefix(mediaType, prefix+"/") {
			return true
		}
	}
	return false
}

// normalizeAccept validates a file column's allow-list: at most
// MaxFileAcceptTypes entries, each type/subtype or type/* (lower-cased, an
// alias folded onto its canonical spelling), none twice. Order is kept.
func normalizeAccept(column string, in []string) ([]string, error) {
	if len(in) > MaxFileAcceptTypes {
		return nil, fielderr.New("accept", "File column %q lists %d accepted media types, past the maximum %d.", column, len(in), MaxFileAcceptTypes)
	}
	seen := make(map[string]bool, len(in))
	out := make([]string, 0, len(in))
	for _, raw := range in {
		entry := strings.ToLower(strings.TrimSpace(raw))
		if entry != "*/*" && !mediaRangePattern.MatchString(entry) {
			return nil, fielderr.New("accept", "%q is not a media type: write one as type/subtype (application/pdf) or type/* (image/*).", raw)
		}
		if alias, ok := mediaAliases[entry]; ok {
			entry = alias
		}
		if seen[entry] {
			return nil, fielderr.New("accept", "File column %q lists %q twice.", column, entry)
		}
		seen[entry] = true
		out = append(out, entry)
	}
	return out, nil
}

// FileTypeError refuses an upload a file column's allow-list does not admit.
type FileTypeError struct {
	Column string
	// Type is the type the upload was resolved to, from its bytes.
	Type   string
	Accept []string
}

func (err *FileTypeError) Error() string {
	return fmt.Sprintf("datastore: column %q accepts %s; this file is %s", err.Column, strings.Join(err.Accept, ", "), err.Type)
}
