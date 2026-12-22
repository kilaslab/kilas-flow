package cli

import (
	"io"
	"mime"
	"strconv"
	"strings"
	"unicode/utf8"
)

// fileContent is a file a verb read, carried in the envelope: as text when it
// is text, and as base64 otherwise, so any bytes survive the JSON around them.
type fileContent struct {
	Name        string `json:"name,omitempty"`
	ContentType string `json:"contentType,omitempty"`
	Bytes       int    `json:"bytes"`
	Text        string `json:"text,omitempty"`
	Base64      []byte `json:"base64,omitempty"`
}

// textTypes are the media types outside text/* whose bytes are read as text.
var textTypes = map[string]bool{
	"application/json": true, "application/x-ndjson": true, "application/xml": true, "image/svg+xml": true,
}

// fileOutUsage is the --out usage the verbs that read a file share.
const fileOutUsage = "write the file to this path; - streams its bytes to stdout; without it the envelope carries the content, as text or as base64"

// writeFile puts a file response where --out asked for it: into the envelope,
// a file on this machine, or raw on stdout.
//
// The default is the envelope and not stdout, unlike `datastore export`: these
// files are of any type, and an MCP result or a terminal cannot carry raw
// bytes.
func writeFile(ctx *Context, out string, resp *Response) error {
	out = strings.TrimSpace(out)
	if out == "-" && ctx.Env.overMCP {
		// A tool result is JSON text: raw bytes in it would come back changed.
		out = ""
	}

	switch out {
	case "":
		content := fileContent{Name: attachmentName(resp), ContentType: resp.ContentType, Bytes: len(resp.Body)}
		if isText(resp.ContentType, resp.Body) {
			content.Text = string(resp.Body)
		} else {
			content.Base64 = resp.Body
		}
		ctx.Data = content
		if ctx.Flags != nil && ctx.Flags.Quiet && !ctx.Flags.JSON {
			ctx.warn("--quiet prints nothing of the file: pass --out <path>, or --out - for its bytes")
		}

		return nil
	case "-":
		if _, err := stdout(ctx.Env).Write(resp.Body); err != nil {
			return outputWriteError("could not write the file to stdout: %v", err)
		}
		ctx.Streamed = true

		return nil
	}

	// 0600, for the reason `datastore export` has: it is the tenant's data.
	if err := ctx.Env.localFS().WriteFile(out, resp.Body, 0o600); err != nil {
		return outputWriteError("could not write %s: %v", out, err)
	}
	ctx.Data = apiWritten{Path: out, Bytes: len(resp.Body), ContentType: resp.ContentType}
	ctx.Primary = out

	return nil
}

// isText reports whether a body can be shown as text without losing a byte.
func isText(contentType string, body []byte) bool {
	media, _, err := mime.ParseMediaType(contentType)
	if err != nil || (!strings.HasPrefix(media, "text/") && !textTypes[media]) {
		return false
	}

	return utf8.Valid(body)
}

// attachmentName is the file name the response's Content-Disposition gives.
func attachmentName(resp *Response) string {
	_, parameters, err := mime.ParseMediaType(resp.Header.Get("Content-Disposition"))
	if err != nil {
		return ""
	}

	return parameters["filename"]
}

// humanFile prints a file's text, or what a file that is not text is and how to
// save it: base64 on a terminal helps nobody.
func humanFile(w io.Writer, data any) {
	switch file := data.(type) {
	case fileContent:
		if len(file.Base64) == 0 {
			_, _ = io.WriteString(w, file.Text)
			if !strings.HasSuffix(file.Text, "\n") {
				_, _ = io.WriteString(w, "\n")
			}

			return
		}
		printKV(w, [][2]string{
			{"name", file.Name},
			{"contentType", file.ContentType},
			{"bytes", strconv.Itoa(file.Bytes)},
			{"content", "not text; pass --out <path> to save it"},
		})
	case apiWritten:
		printKV(w, [][2]string{{"path", file.Path}, {"bytes", strconv.Itoa(file.Bytes)}})
	default:
		printJSONValue(w, data)
	}
}
