package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"strings"

	"go.yaml.in/yaml/v3"
)

// requireSignInInDocument adds the credential requirement to the OpenAPI
// document of a server that started without a sign-in, from the moment it asks
// for one. Until then it passes the document on as it is.
//
// The operations that need no credential say so themselves, whatever the root
// of the document says (markPublicOperations), so the root is all there is to
// change.
func requireSignInInDocument(signIn interface{ On(context.Context) bool }) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			extension, isDocument := documentExtension(r.URL.Path)
			if !isDocument || r.Method != http.MethodGet || !signIn.On(r.Context()) {
				next.ServeHTTP(w, r)
				return
			}
			served := &heldResponse{ResponseWriter: w, status: http.StatusOK}
			next.ServeHTTP(served, r)
			document := served.body.Bytes()
			if served.status == http.StatusOK {
				if changed, err := withSignInRequirement(document, extension); err == nil {
					document = changed
				}
			}
			w.WriteHeader(served.status)
			_, _ = w.Write(document)
		})
	}
}

// heldResponse keeps what a handler writes instead of sending it.
type heldResponse struct {
	http.ResponseWriter
	status int
	body   bytes.Buffer
}

func (held *heldResponse) WriteHeader(status int) { held.status = status }

func (held *heldResponse) Write(content []byte) (int, error) { return held.body.Write(content) }

func documentExtension(path string) (string, bool) {
	rest, found := strings.CutPrefix(path, OpenAPIPath)
	if !found {
		return "", false
	}
	extension := strings.TrimPrefix(rest, "-3.0")
	return extension, extension == ".json" || extension == ".yaml"
}

func withSignInRequirement(document []byte, extension string) ([]byte, error) {
	if extension == ".yaml" {
		requirement, err := yaml.Marshal(map[string]any{"security": signInRequirement()})
		if err != nil {
			return nil, err
		}
		return append(bytes.TrimRight(document, "\n"), append([]byte("\n"), requirement...)...), nil
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(document, &fields); err != nil {
		return nil, err
	}
	requirement, err := json.Marshal(signInRequirement())
	if err != nil {
		return nil, err
	}
	fields["security"] = requirement
	return json.Marshal(fields)
}
