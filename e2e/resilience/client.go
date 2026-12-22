package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// object is a decoded JSON object.
type object = map[string]any

// api is a small JSON client for one credential.
type api struct {
	base   string // http://host:port
	token  string
	header http.Header
	client *http.Client
}

func newAPI(base, token string) *api {
	return &api{base: base, token: token, header: http.Header{}, client: &http.Client{
		Timeout: 60 * time.Second,
		// A redirect is an answer to look at, never one to follow.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
}

// answer is one response, read to its end.
type answer struct {
	Status int
	Header http.Header
	Body   []byte
}

// JSON decodes the body, or returns nil when it is not an object.
func (reply answer) JSON() object {
	var decoded object
	_ = json.Unmarshal(reply.Body, &decoded)
	return decoded
}

func (reply answer) text() string {
	text := strings.TrimSpace(string(reply.Body))
	if len(text) > 400 {
		text = text[:400] + "…"
	}
	return text
}

// send makes one request. path is absolute from the server's root. body may be
// nil, a []byte sent as it is, or anything JSON can encode.
func (client *api) send(ctx context.Context, method, path string, body any, headers ...string) (answer, error) {
	var reader io.Reader
	contentType := ""
	switch typed := body.(type) {
	case nil:
	case []byte:
		reader = bytes.NewReader(typed)
	default:
		encoded, err := json.Marshal(body)
		if err != nil {
			return answer{}, err
		}
		reader, contentType = bytes.NewReader(encoded), "application/json"
	}
	url := path
	if strings.HasPrefix(path, "/") {
		url = client.base + path
	}
	request, err := http.NewRequestWithContext(ctx, method, url, reader)
	if err != nil {
		return answer{}, err
	}
	for name, values := range client.header {
		request.Header[name] = values
	}
	if client.token != "" {
		request.Header.Set("Authorization", "Bearer "+client.token)
	}
	if contentType != "" {
		request.Header.Set("Content-Type", contentType)
	}
	for index := 0; index+1 < len(headers); index += 2 {
		request.Header.Set(headers[index], headers[index+1])
	}
	response, err := client.client.Do(request)
	if err != nil {
		return answer{}, err
	}
	defer response.Body.Close()
	payload, err := io.ReadAll(response.Body)
	return answer{Status: response.StatusCode, Header: response.Header, Body: payload}, err
}

// call makes one API request and expects a 2xx answer.
func (client *api) call(ctx context.Context, method, path string, body any, headers ...string) (object, error) {
	reply, err := client.send(ctx, method, "/api/v1"+path, body, headers...)
	if err != nil {
		return nil, err
	}
	if reply.Status/100 != 2 {
		return nil, fmt.Errorf("%s %s: %d %s", method, path, reply.Status, reply.text())
	}
	return reply.JSON(), nil
}

// text reads a string out of a decoded object, "" when it is not there.
func text(from object, key string) string {
	value, _ := from[key].(string)
	return value
}

// list reads an array of objects out of a decoded answer.
func list(from object, key string) []object {
	raw, _ := from[key].([]any)
	items := make([]object, 0, len(raw))
	for _, entry := range raw {
		if item, ok := entry.(object); ok {
			items = append(items, item)
		}
	}
	return items
}

// eventually polls check until it returns nil or the limit passes, and returns
// its last error.
func eventually(ctx context.Context, limit time.Duration, check func() error) error {
	deadline := time.Now().Add(limit)
	for {
		err := check()
		if err == nil {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("still not after %s: %w", limit, err)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(200 * time.Millisecond):
		}
	}
}
