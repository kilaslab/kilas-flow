package nodes

import (
	"bytes"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"strings"

	"github.com/kilaslab/kilas-flow/internal/binary"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// The HTTP Request node's multipart body (FEAT-c81kp3): n8n's
// `contentType: multipart-form-data` with its text and binary parts, so a
// workflow that uploads a file — a transcription, a document to an API, an
// attachment — imports as runnable instead of blocked.
const (
	// httpFormPartsGroup is the fixed collection group the parts sit under.
	httpFormPartsGroup = HTTPFormPartsGroup
	// httpFormText and httpFormBinary are n8n's parameterType values.
	httpFormText   = HTTPFormText
	httpFormBinary = HTTPFormBinary
)

// The multipart parameter's shape, exported for the n8n importer, which
// writes it: `formParts: {parts: [{parameterType, name, value |
// inputDataFieldName}]}`.
const (
	HTTPFormPartsGroup = "parts"
	HTTPFormText       = "formData"
	HTTPFormBinary     = "formBinaryData"
)

// multipartHeaderEscaper makes a value safe inside a quoted header parameter:
// quotes and backslashes are escaped and a line break, which would end the
// header and start another, is removed.
var multipartHeaderEscaper = strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\r", "", "\n", "")

// multipartSegment is one stretch of the body: bytes the writer produced (a
// boundary, a part's headers, a text value) and, after them, a stored file.
type multipartSegment struct {
	prefix   []byte
	binaryID string
	size     int64
}

// multipartBody is a multipart/form-data body whose files are read from binary
// storage while the request is being sent, never held in memory or in the
// item. Its length is known in advance — each file's size is read when the
// body is built — so the request carries a Content-Length rather than going
// chunked, which some upload APIs refuse.
//
// The body can be opened more than once, which is what lets the client replay
// it on a 307 or 308 redirect or a retried HTTP/2 stream.
type multipartBody struct {
	boundary string
	segments []multipartSegment
	binaries engine.BinaryStore
	length   int64
}

// newMultipartBody builds the body from the node's resolved formParts for one
// item. Each file is looked up now, so a part naming a binary property the
// item does not carry, or a payload storage no longer holds, fails before
// anything is sent. Its size is what storage recorded when it was written,
// which binary storage bounded by its own configured limit then.
func newMultipartBody(parameters map[string]any, item workflow.Item, binaries engine.BinaryStore) (*multipartBody, error) {
	rows, err := httpFormRows(parameters["formParts"])
	if err != nil {
		return nil, err
	}
	var buffer bytes.Buffer
	writer := multipart.NewWriter(&buffer)
	body := &multipartBody{boundary: writer.Boundary(), binaries: binaries}
	for index, row := range rows {
		name := strings.TrimSpace(textValue(row["name"], ""))
		if name == "" {
			return nil, fmt.Errorf("form part %d has no name", index+1)
		}
		header := textproto.MIMEHeader{}
		switch kind := textValue(row["parameterType"], httpFormText); kind {
		case httpFormText:
			header.Set("Content-Disposition", `form-data; name="`+multipartHeaderEscaper.Replace(name)+`"`)
			part, err := writer.CreatePart(header)
			if err != nil {
				return nil, fmt.Errorf("build the multipart body: %w", err)
			}
			if _, err := io.WriteString(part, textValue(row["value"], "")); err != nil {
				return nil, fmt.Errorf("build the multipart body: %w", err)
			}
		case httpFormBinary:
			property, err := fileField(row, "inputDataFieldName")
			if err != nil {
				return nil, fmt.Errorf("form part %q: %w", name, err)
			}
			reference, carried := item.Binary[property]
			if !carried || reference.ID == "" {
				return nil, fmt.Errorf("form part %q reads binary property %q, which the item does not carry", name, property)
			}
			if binaries == nil {
				return nil, fmt.Errorf("form part %q sends a file: %w", name, binary.ErrNotConfigured)
			}
			size, err := storedSize(binaries, reference.ID)
			if err != nil {
				return nil, fmt.Errorf("form part %q: read binary property %q: %w", name, property, err)
			}
			fileName := plainFileName(reference.FileName)
			if fileName == "" {
				fileName = property
			}
			mediaType := multipartMediaType(reference.MediaType)
			header.Set("Content-Disposition", `form-data; name="`+multipartHeaderEscaper.Replace(name)+
				`"; filename="`+multipartHeaderEscaper.Replace(fileName)+`"`)
			header.Set("Content-Type", mediaType)
			if _, err := writer.CreatePart(header); err != nil {
				return nil, fmt.Errorf("build the multipart body: %w", err)
			}
			body.segments = append(body.segments, multipartSegment{
				prefix: append([]byte(nil), buffer.Bytes()...), binaryID: reference.ID, size: size,
			})
			buffer.Reset()
		default:
			return nil, fmt.Errorf("form part %q has type %q; use %s or %s", name, kind, httpFormText, httpFormBinary)
		}
	}
	if err := writer.Close(); err != nil {
		return nil, fmt.Errorf("build the multipart body: %w", err)
	}
	body.segments = append(body.segments, multipartSegment{prefix: append([]byte(nil), buffer.Bytes()...)})
	for _, segment := range body.segments {
		body.length += int64(len(segment.prefix)) + segment.size
	}
	return body, nil
}

// multipartMediaType is a file part's Content-Type: the stored media type,
// parsed and written out again, or application/octet-stream when it does not
// parse. Escaping it like a quoted parameter would break a well-formed one —
// `text/plain; charset="utf-8"` came out with backslashes no server reads —
// and a value that does not parse, a line break included, is no media type.
func multipartMediaType(stored string) string {
	if parsed, params, err := mime.ParseMediaType(strings.TrimSpace(stored)); err == nil {
		if formatted := mime.FormatMediaType(parsed, params); formatted != "" {
			return formatted
		}
	}
	return "application/octet-stream"
}

// storedSize opens a payload only to learn its size, and closes it again.
func storedSize(binaries engine.BinaryStore, id string) (int64, error) {
	reader, stored, err := binaries.Get(id)
	if err != nil {
		return 0, err
	}
	_ = reader.Close()
	if stored.Size < 0 {
		return 0, fmt.Errorf("binary storage reported no size")
	}
	return stored.Size, nil
}

// httpFormRows reads the formParts fixed collection.
func httpFormRows(value any) ([]map[string]any, error) {
	if value == nil {
		return nil, nil
	}
	collection, ok := value.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("form parts must be a list of parts")
	}
	raw, present := collection[httpFormPartsGroup]
	if !present || raw == nil {
		return nil, nil
	}
	list, ok := raw.([]any)
	if !ok {
		return nil, fmt.Errorf("form parts must be a list of parts")
	}
	rows := make([]map[string]any, 0, len(list))
	for _, entry := range list {
		row, ok := entry.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("form parts must be a list of parts")
		}
		rows = append(rows, row)
	}
	return rows, nil
}

func (body *multipartBody) contentType() string {
	return "multipart/form-data; boundary=" + body.boundary
}

// attach sets the body on a request, with its length and a way to replay it.
func (body *multipartBody) attach(request *http.Request) error {
	reader, err := body.open()
	if err != nil {
		return err
	}
	request.Body = reader
	request.ContentLength = body.length
	request.GetBody = body.open
	return nil
}

func (body *multipartBody) open() (io.ReadCloser, error) {
	return &multipartReader{body: body}, nil
}

// multipartReader streams the segments in order, opening each stored file as
// it is reached and closing it once read. A file that turns out shorter than
// its recorded size ends the body early, which the transport reports as a
// length mismatch rather than sending a part that silently lost bytes.
type multipartReader struct {
	body    *multipartBody
	index   int
	inFile  bool
	offset  int
	current io.ReadCloser
	file    io.Reader
}

func (reader *multipartReader) Read(buffer []byte) (int, error) {
	for reader.index < len(reader.body.segments) {
		segment := reader.body.segments[reader.index]
		if !reader.inFile {
			if reader.offset < len(segment.prefix) {
				count := copy(buffer, segment.prefix[reader.offset:])
				reader.offset += count
				return count, nil
			}
			if segment.binaryID == "" {
				reader.next()
				continue
			}
			opened, _, err := reader.body.binaries.Get(segment.binaryID)
			if err != nil {
				return 0, fmt.Errorf("read a form part's file: %w", err)
			}
			reader.current, reader.file, reader.inFile = opened, io.LimitReader(opened, segment.size), true
		}
		count, err := reader.file.Read(buffer)
		if err == io.EOF {
			_ = reader.current.Close()
			reader.current, reader.file = nil, nil
			reader.next()
			if count > 0 {
				return count, nil
			}
			continue
		}
		return count, err
	}
	return 0, io.EOF
}

func (reader *multipartReader) next() {
	reader.index++
	reader.offset = 0
	reader.inFile = false
}

func (reader *multipartReader) Close() error {
	if reader.current != nil {
		err := reader.current.Close()
		reader.current, reader.file = nil, nil
		return err
	}
	return nil
}
