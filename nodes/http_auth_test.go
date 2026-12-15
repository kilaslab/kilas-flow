package nodes_test

import (
	"bytes"
	"context"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/credentials"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// FEAT-c81kp3: the HTTP Request node's authentication modes and multipart
// bodies.

func authorizationEcho(t *testing.T) (*httptest.Server, *string) {
	t.Helper()
	seen := new(string)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		*seen = r.Header.Get("Authorization")
		_, _ = w.Write([]byte(`{}`))
	}))
	t.Cleanup(server.Close)
	return server, seen
}

func TestHTTPRequestSignsWithThePredefinedCredentialTypeItNames(t *testing.T) {
	t.Parallel()
	server, seen := authorizationEcho(t)
	resolver := &stubCredentials{credential: engine.Credential{
		ID: "cred-ai", Name: "OpenAI", Type: "openAiApi", Fields: map[string]string{"apiKey": "sk-test"}, AllowedDomains: []string{"127.0.0.1"},
	}}
	ir := httpNode(map[string]any{
		"method": "GET", "url": server.URL,
		"authentication": nodes.HTTPAuthPredefined, "nodeCredentialType": "openAiApi",
	})
	ir.Credentials = map[string]string{"openAiApi": "cred-ai"}
	if _, err := nodes.NewHTTPExecutor(localPolicy()).Execute(context.Background(), ir, workflow.NodeInput{}, engine.Request{Credentials: resolver}); err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if *seen != "Bearer sk-test" {
		t.Fatalf("Authorization = %q, want the OpenAI key as its type places it", *seen)
	}

	// A type that cannot sign a request is refused before anything resolves.
	ir.Parameters["nodeCredentialType"] = "postgres"
	ir.Credentials = map[string]string{"postgres": "cred-db"}
	resolver.calls = nil
	_, err := nodes.NewHTTPExecutor(localPolicy()).Execute(context.Background(), ir, workflow.NodeInput{}, engine.Request{Credentials: resolver})
	if err == nil || len(resolver.calls) != 0 {
		t.Fatalf("Execute() error = %v after %d resolves, want postgres refused unresolved", err, len(resolver.calls))
	}

	// Naming a type with none attached is an error, never an unsigned request.
	ir.Parameters["nodeCredentialType"] = "openAiApi"
	ir.Credentials = nil
	if _, err := nodes.NewHTTPExecutor(localPolicy()).Execute(context.Background(), ir, workflow.NodeInput{}, engine.Request{Credentials: resolver}); err == nil {
		t.Fatal("a predefined mode with no credential attached sent the request")
	}
}

func TestHTTPRequestSignsWithTheGenericOAuth2Token(t *testing.T) {
	t.Parallel()
	server, seen := authorizationEcho(t)
	resolver := &stubCredentials{credential: engine.Credential{
		ID: "cred-oauth", Name: "Reports", Type: credentials.OAuth2Type,
		Fields: map[string]string{"clientId": "cid", "access_token": "at-123"},
	}}
	ir := httpNode(map[string]any{
		"method": "GET", "url": server.URL,
		"authentication": nodes.HTTPAuthGeneric, "genericAuthType": credentials.OAuth2Type,
	})
	ir.Credentials = map[string]string{credentials.OAuth2Type: "cred-oauth"}
	if _, err := nodes.NewHTTPExecutor(localPolicy()).Execute(context.Background(), ir, workflow.NodeInput{}, engine.Request{Credentials: resolver}); err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if *seen != "Bearer at-123" {
		t.Fatalf("Authorization = %q", *seen)
	}

	// Never connected: said plainly, and nothing goes out with an empty token.
	resolver.credential.Fields = map[string]string{"clientId": "cid"}
	*seen = "unset"
	_, err := nodes.NewHTTPExecutor(localPolicy()).Execute(context.Background(), ir, workflow.NodeInput{}, engine.Request{Credentials: resolver})
	if err == nil || !strings.Contains(err.Error(), "Connect") || *seen != "unset" {
		t.Fatalf("Execute() error = %v (server saw %q), want a Connect hint and no request", err, *seen)
	}
}

func TestHTTPRequestWithAuthenticationNoneSendsNoCredential(t *testing.T) {
	t.Parallel()
	server, seen := authorizationEcho(t)
	resolver := &stubCredentials{credential: engine.Credential{
		ID: "cred-1", Name: "Partner", Type: "httpBearerAuth", Fields: map[string]string{"token": "t"},
	}}
	ir := httpNode(map[string]any{"method": "GET", "url": server.URL, "authentication": nodes.HTTPAuthNone})
	ir.Credentials = map[string]string{"httpBearerAuth": "cred-1"}
	if _, err := nodes.NewHTTPExecutor(localPolicy()).Execute(context.Background(), ir, workflow.NodeInput{}, engine.Request{Credentials: resolver}); err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if *seen != "" || len(resolver.calls) != 0 {
		t.Fatalf("Authorization = %q after %d resolves, want nothing", *seen, len(resolver.calls))
	}
}

func TestCompilerAdmitsOnlyThePredefinedTypeTheHTTPNodeNames(t *testing.T) {
	t.Parallel()
	document := func(parameters map[string]any, attached map[string]string) workflow.Document {
		return workflow.Document{
			SchemaVersion: workflow.CurrentSchemaVersion, ID: "wf_http", Name: "HTTP",
			Nodes: []workflow.Node{
				{ID: "trigger", Name: "Manual Trigger", Type: "kilasflow.manual", TypeVersion: workflow.V(1)},
				{ID: "http", Name: "Call", Type: "kilasflow.httpRequest", TypeVersion: workflow.V(1), Parameters: parameters, Credentials: attached},
			},
			Connections: []workflow.Connection{{
				ID: "c", Kind: workflow.ConnectionMain,
				Source: workflow.Endpoint{NodeID: "trigger", Port: "main"}, Target: workflow.Endpoint{NodeID: "http", Port: "main"},
			}},
			Settings: map[string]any{},
		}
	}
	predefined := map[string]any{
		"method": "GET", "url": "https://api.openai.com/v1/models",
		"authentication": nodes.HTTPAuthPredefined, "nodeCredentialType": "openAiApi",
	}
	if _, err := workflow.Compile(document(predefined, map[string]string{"openAiApi": "c1"}), aiRegistry(t)); err != nil {
		t.Fatalf("Compile() error = %v, want the named type admitted", err)
	}
	if _, err := workflow.Compile(document(predefined, map[string]string{"telegramApi": "c1"}), aiRegistry(t)); err == nil {
		t.Fatal("a type the node does not name was admitted")
	}
	generic := map[string]any{"method": "GET", "url": "https://api.openai.com/v1/models"}
	if _, err := workflow.Compile(document(generic, map[string]string{"openAiApi": "c1"}), aiRegistry(t)); err == nil {
		t.Fatal("a predefined type was admitted without the predefined mode naming it")
	}
	if _, err := workflow.Compile(document(generic, map[string]string{credentials.OAuth2Type: "c1"}), aiRegistry(t)); err != nil {
		t.Fatalf("Compile() error = %v, want the generic OAuth2 type declared", err)
	}
	sql := map[string]any{"method": "GET", "url": "https://x.example", "authentication": nodes.HTTPAuthPredefined, "nodeCredentialType": "postgres"}
	if _, err := workflow.Compile(document(sql, map[string]string{"postgres": "c1"}), aiRegistry(t)); err == nil {
		t.Fatal("a database credential was admitted to sign an HTTP request")
	}
}

func TestHTTPCredentialTypeOptionsListSignableTypesOnly(t *testing.T) {
	t.Parallel()
	offered := map[any]bool{}
	for _, option := range nodes.HTTPCredentialTypeOptions() {
		offered[option.Value] = true
	}
	for _, want := range []string{"openAiApi", credentials.GoogleSheetsOAuthType, "slackApi"} {
		if !offered[want] {
			t.Errorf("%s is not offered", want)
		}
	}
	for _, refused := range []string{"postgres", "smtp", "httpBearerAuth", credentials.OAuth2Type} {
		if offered[refused] {
			t.Errorf("%s is offered", refused)
		}
	}
}

func multipartNode(url string, parts ...map[string]any) workflow.IRNode {
	rows := make([]any, 0, len(parts))
	for _, part := range parts {
		rows = append(rows, part)
	}
	return httpNode(map[string]any{
		"method": "POST", "url": url, "sendBody": true, "bodyType": "multipart",
		"formParts": map[string]any{nodes.HTTPFormPartsGroup: rows},
	})
}

func TestHTTPRequestStreamsAMultipartBodyFromBinaryStorage(t *testing.T) {
	t.Parallel()
	type received struct {
		contentLength int64
		fields        map[string]string
		fileName      string
		fileType      string
		file          []byte
	}
	got := make(chan received, 2)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/moved" {
			http.Redirect(w, r, "/upload", http.StatusTemporaryRedirect)
			return
		}
		mediaType, params, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if err != nil || mediaType != "multipart/form-data" {
			t.Errorf("Content-Type = %q", r.Header.Get("Content-Type"))
			return
		}
		reader := multipart.NewReader(r.Body, params["boundary"])
		result := received{contentLength: r.ContentLength, fields: map[string]string{}}
		for {
			part, err := reader.NextPart()
			if err == io.EOF {
				break
			}
			if err != nil {
				t.Errorf("NextPart() error = %v", err)
				return
			}
			contents, _ := io.ReadAll(part)
			if part.FileName() != "" {
				result.fileName, result.fileType, result.file = part.FileName(), part.Header.Get("Content-Type"), contents
				continue
			}
			result.fields[part.FormName()] = string(contents)
		}
		got <- result
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer server.Close()

	store := binaryStore(t)
	audio := bytes.Repeat([]byte("RIFF-audio-"), 4096)
	reference, err := store.Put(`clip "1".wav`, "audio/wav", bytes.NewReader(audio))
	if err != nil {
		t.Fatalf("Put() error = %v", err)
	}
	item := workflow.Item{JSON: map[string]any{"lang": "en"}, Binary: map[string]workflow.BinaryRef{"audio": reference}}
	ir := multipartNode(server.URL+"/upload",
		map[string]any{"parameterType": nodes.HTTPFormText, "name": "model", "value": "whisper-1"},
		map[string]any{"parameterType": nodes.HTTPFormBinary, "name": "file", "inputDataFieldName": "audio"},
		map[string]any{"name": "language", "value": map[string]any{"mode": "expression", "value": "{{ $json.lang }}"}},
	)
	if _, err := nodes.NewHTTPExecutor(localPolicy()).Execute(context.Background(), ir,
		workflow.NodeInput{"main": {item}}, engine.Request{Binaries: store}); err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	result := <-got
	if result.fields["model"] != "whisper-1" || result.fields["language"] != "en" {
		t.Fatalf("fields = %v", result.fields)
	}
	if !bytes.Equal(result.file, audio) || result.fileType != "audio/wav" || result.fileName != `clip "1".wav` {
		t.Fatalf("file = %d bytes, %q, %q", len(result.file), result.fileName, result.fileType)
	}
	if result.contentLength <= int64(len(audio)) {
		t.Fatalf("Content-Length = %d, want the whole body's length, not chunked", result.contentLength)
	}

	// A 307 re-sends the body, which is re-read from storage.
	ir.Parameters["url"] = server.URL + "/moved"
	ir.Parameters["followRedirects"] = true
	if _, err := nodes.NewHTTPExecutor(localPolicy()).Execute(context.Background(), ir,
		workflow.NodeInput{"main": {item}}, engine.Request{Binaries: store}); err != nil {
		t.Fatalf("Execute() after a 307 error = %v", err)
	}
	if replayed := <-got; !bytes.Equal(replayed.file, audio) {
		t.Fatalf("replayed file = %d bytes", len(replayed.file))
	}
}

func TestHTTPRequestMultipartRefusesAMissingFileBeforeSending(t *testing.T) {
	t.Parallel()
	called := false
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { called = true }))
	defer server.Close()
	ir := multipartNode(server.URL, map[string]any{"parameterType": nodes.HTTPFormBinary, "name": "file", "inputDataFieldName": "data"})
	_, err := nodes.NewHTTPExecutor(localPolicy()).Execute(context.Background(), ir,
		workflow.NodeInput{"main": {{JSON: map[string]any{}}}}, engine.Request{Binaries: binaryStore(t)})
	if err == nil || !strings.Contains(err.Error(), `binary property "data"`) || called {
		t.Fatalf("Execute() error = %v, called = %v", err, called)
	}
}
