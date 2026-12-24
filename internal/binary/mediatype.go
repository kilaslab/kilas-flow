package binary

import (
	"bufio"
	"bytes"
	"io"
	"mime"
	"net/http"
	"path"
	"strings"
)

// typesByExtension are the types a file's name says, for the kinds of file
// workflows pass around.
//
// A table of our own because mime.TypeByExtension reads the machine's: the
// official image has none, so a voice note named .oga was audio on a laptop
// and an unknown file in production.
//
// What a browser would run or render as a document is left out on purpose:
// HTML, SVG, XML and scripts. A type from here is a guess from a name somebody
// else chose, and a guess must not make a stored file a page.
//
// Of pictures only the four kinds that AI providers and browsers take are here.
// An agent sends its model every file that is an image/ one, and a single
// picture the provider does not know, a phone's HEIC or a scanner's TIFF, fails
// the whole request. Left a plain file, it is passed over.
var typesByExtension = map[string]string{
	".aac": "audio/aac", ".aif": "audio/aiff", ".aiff": "audio/aiff", ".amr": "audio/amr",
	".flac": "audio/flac", ".m4a": "audio/mp4", ".m4b": "audio/mp4", ".mid": "audio/midi",
	".midi": "audio/midi", ".mp3": "audio/mpeg", ".mpga": "audio/mpeg", ".oga": "audio/ogg",
	".ogg": "audio/ogg", ".opus": "audio/ogg", ".wav": "audio/wav", ".weba": "audio/webm",
	".wma": "audio/x-ms-wma",

	".3gp": "video/3gpp", ".avi": "video/x-msvideo", ".m4v": "video/mp4", ".mkv": "video/x-matroska",
	".mov": "video/quicktime", ".mp4": "video/mp4", ".mpeg": "video/mpeg", ".mpg": "video/mpeg",
	".ogv": "video/ogg", ".webm": "video/webm", ".wmv": "video/x-ms-wmv",

	".gif": "image/gif", ".jpe": "image/jpeg", ".jpeg": "image/jpeg", ".jpg": "image/jpeg",
	".png": "image/png", ".webp": "image/webp",

	".csv": "text/csv", ".ics": "text/calendar", ".log": "text/plain", ".md": "text/markdown",
	".markdown": "text/markdown", ".tsv": "text/tab-separated-values", ".txt": "text/plain", ".vcf": "text/vcard",
	".json": "application/json", ".ndjson": "application/x-ndjson",
	".yaml": "application/yaml", ".yml": "application/yaml",

	".doc": "application/msword", ".epub": "application/epub+zip", ".pdf": "application/pdf", ".rtf": "application/rtf",
	".docx": "application/vnd.openxmlformats-officedocument.wordprocessingml.document",
	".odp":  "application/vnd.oasis.opendocument.presentation",
	".ods":  "application/vnd.oasis.opendocument.spreadsheet",
	".odt":  "application/vnd.oasis.opendocument.text",
	".ppt":  "application/vnd.ms-powerpoint",
	".pptx": "application/vnd.openxmlformats-officedocument.presentationml.presentation",
	".xls":  "application/vnd.ms-excel",
	".xlsx": "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet",

	".7z": "application/x-7z-compressed", ".gz": "application/gzip", ".rar": "application/vnd.rar",
	".tar": "application/x-tar", ".tgz": "application/gzip", ".zip": "application/zip",
}

// TypeByName is the media type a file's name says, or empty for a name that
// says none, and for a page or a script: see typesByExtension.
func TypeByName(name string) string {
	return typesByExtension[strings.ToLower(path.Ext(strings.TrimSpace(name)))]
}

// MediaType is what a downloaded file is.
//
// The declared type holds when it says something. A server that serves files
// without looking at them says nothing, or that it is just bytes; Telegram
// does for every voice note and photo. Then the name decides, and after it the
// first bytes. When neither knows, the declared type stays as it was.
//
// Two kinds of file are told by their bytes whatever the name is: a picture,
// because a provider refuses a PNG that is called a JPEG, and a PDF.
//
// The answer is never a type a browser would run that was not declared.
func MediaType(declared, name string, contents []byte) string {
	if !untyped(declared) {
		return declared
	}
	recognized := typeByContents(contents)
	if recognized == "application/pdf" || strings.HasPrefix(recognized, "image/") {
		return recognized
	}
	// A picture in one of these types would have been recognized.
	if named := TypeByName(name); named != "" && !strings.HasPrefix(named, "image/") {
		return named
	}
	if recognized != "" {
		return recognized
	}
	return declared
}

// Identify is MediaType for a body that is still being read. It answers the
// type and the whole body again.
func Identify(declared, name string, body io.Reader) (string, io.Reader) {
	if !untyped(declared) {
		return declared, body
	}
	buffered := bufio.NewReaderSize(body, sniffedBytes)
	// A short body is no error here, and a failing one fails again when it is
	// stored.
	head, _ := buffered.Peek(sniffedBytes)
	return MediaType(declared, name, head), buffered
}

// sniffedBytes is as much as http.DetectContentType looks at.
const sniffedBytes = 512

// untyped reports a declared type that says nothing about the file.
func untyped(declared string) bool {
	essence, _, err := mime.ParseMediaType(declared)
	if err != nil {
		essence, _, _ = strings.Cut(declared, ";")
	}
	switch strings.ToLower(strings.TrimSpace(essence)) {
	// The third is what Amazon S3 answers for an object stored without a type,
	// and the last leaves open whether it is sound or film.
	case "", "application/octet-stream", "binary/octet-stream", "application/ogg":
		return true
	}
	return false
}

// typeByContents is what the first bytes say, or empty when they do not name
// one kind of file. Text is not one: it can be a table, a program or a page.
func typeByContents(contents []byte) string {
	head := contents[:min(len(contents), sniffedBytes)]
	switch {
	// The sniffer calls every Ogg file application/ogg. The first packet names
	// the codec, and all but Theora are sound.
	case bytes.HasPrefix(head, []byte("OggS")):
		if bytes.Contains(head, []byte("\x80theora")) {
			return "video/ogg"
		}
		for _, codec := range []string{"OpusHead", "\x01vorbis", "Speex   ", "\x7fFLAC"} {
			if bytes.Contains(head, []byte(codec)) {
				return "audio/ogg"
			}
		}
		return "application/ogg"
	// And an M4A video/mp4, or nothing.
	case len(head) >= 12 && (string(head[4:12]) == "ftypM4A " || string(head[4:12]) == "ftypM4B "):
		return "audio/mp4"
	case bytes.HasPrefix(head, []byte("fLaC")):
		return "audio/flac"
	case bytes.HasPrefix(head, []byte("#!AMR")):
		return "audio/amr"
	}
	sniffed := http.DetectContentType(head)
	switch sniffed {
	case "image/png", "image/jpeg", "image/gif", "image/webp":
		return sniffed
	// The sniffer's names for what typesByExtension names otherwise.
	case "audio/wave":
		return "audio/wav"
	case "video/avi":
		return "video/x-msvideo"
	case "application/x-gzip":
		return "application/gzip"
	case "application/x-rar-compressed":
		return "application/vnd.rar"
	}
	if strings.HasPrefix(sniffed, "text/") || strings.HasPrefix(sniffed, "image/") || untyped(sniffed) {
		return ""
	}
	return sniffed
}
