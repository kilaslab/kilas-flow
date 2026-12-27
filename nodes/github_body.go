package nodes

import (
	"bytes"
	"encoding/json"
	"io"
	"maps"
	"net/http"
	"strings"
)

// gitHubContent is a file as base64, which JSON holds as it is.
type gitHubContent string

// setGitHubBody gives a request its JSON. A file goes from where it is, since encoding
// the object with it would copy it several times.
func setGitHubBody(request *http.Request, body any) error {
	fields, _ := body.(map[string]any)
	content, sendsFile := fields["content"].(gitHubContent)
	if sendsFile {
		fields = maps.Clone(fields)
		delete(fields, "content")
		body = fields
	}
	encoded, err := json.Marshal(body)
	if err != nil {
		return err
	}
	open := func() (io.ReadCloser, error) { return io.NopCloser(bytes.NewReader(encoded)), nil }
	request.ContentLength = int64(len(encoded))
	if sendsFile {
		// A commit always has a message, so there is a field before this one.
		before, after := encoded[:len(encoded)-1], `"}`
		const key = `,"content":"`
		open = func() (io.ReadCloser, error) {
			return io.NopCloser(io.MultiReader(bytes.NewReader(before), strings.NewReader(key), strings.NewReader(string(content)), strings.NewReader(after))), nil
		}
		request.ContentLength = int64(len(before) + len(key) + len(content) + len(after))
	}
	request.GetBody = open
	request.Body, err = open()
	return err
}
