package nodes_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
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

// A part's name comes from an expression and a file's name and media type from
// whatever wrote the binary, an upstream response or a form upload included.
// None of them may end the part's header early and add one of its own, and a
// well-formed media type with a quoted parameter is sent as it was stored.
func TestHTTPRequestMultipartPartHeadersCannotBeInjected(t *testing.T) {
	t.Parallel()
	type part struct {
		name, fileName string
		header         map[string][]string
		body           string
	}
	got := make(chan []part, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, params, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if err != nil {
			t.Errorf("Content-Type = %q", r.Header.Get("Content-Type"))
		}
		reader := multipart.NewReader(r.Body, params["boundary"])
		var parts []part
		for {
			next, err := reader.NextPart()
			if err == io.EOF {
				break
			}
			if err != nil {
				t.Errorf("NextPart() error = %v", err)
				break
			}
			contents, _ := io.ReadAll(next)
			parts = append(parts, part{name: next.FormName(), fileName: next.FileName(), header: next.Header, body: string(contents)})
		}
		got <- parts
		_, _ = w.Write([]byte(`{}`))
	}))
	defer server.Close()

	store := binaryStore(t)
	quoted, err := store.Put("notes\r\nX-Injected: file.txt", `text/plain; charset="utf-8"`, strings.NewReader("hello"))
	if err != nil {
		t.Fatalf("Put() error = %v", err)
	}
	forged, err := store.Put("data.bin", "text/html\r\nX-Injected: type", strings.NewReader("payload"))
	if err != nil {
		t.Fatalf("Put() error = %v", err)
	}
	item := workflow.Item{JSON: map[string]any{}, Binary: map[string]workflow.BinaryRef{"notes": quoted, "blob": forged}}
	ir := multipartNode(server.URL,
		map[string]any{"parameterType": nodes.HTTPFormText, "name": "field\r\nX-Injected: name", "value": "v"},
		map[string]any{"parameterType": nodes.HTTPFormBinary, "name": "notes", "inputDataFieldName": "notes"},
		map[string]any{"parameterType": nodes.HTTPFormBinary, "name": "blob", "inputDataFieldName": "blob"},
	)
	if _, err := nodes.NewHTTPExecutor(localPolicy()).Execute(context.Background(), ir,
		workflow.NodeInput{"main": {item}}, engine.Request{Binaries: store}); err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	parts := <-got
	if len(parts) != 3 {
		t.Fatalf("parts = %+v, want exactly the three the node lists", parts)
	}
	for _, sent := range parts {
		for key := range sent.header {
			if strings.EqualFold(key, "X-Injected") {
				t.Fatalf("part %q carries an injected header: %v", sent.name, sent.header)
			}
		}
	}
	if parts[0].body != "v" || strings.ContainsAny(parts[0].name, "\r\n") {
		t.Fatalf("text part = %+v", parts[0])
	}
	if parts[1].body != "hello" || strings.ContainsAny(parts[1].fileName, "\r\n") {
		t.Fatalf("file part = %+v", parts[1])
	}
	if mediaType, params, err := mime.ParseMediaType(parts[1].header["Content-Type"][0]); err != nil || mediaType != "text/plain" || params["charset"] != "utf-8" {
		t.Fatalf("file Content-Type = %q (%v), want the stored text/plain; charset=utf-8", parts[1].header["Content-Type"], err)
	}
	if parts[2].body != "payload" || parts[2].header["Content-Type"][0] != "application/octet-stream" {
		t.Fatalf("a media type that is not one must be sent as application/octet-stream, got %+v", parts[2])
	}
}

// Predefined mode signs with a type that has its own default hosts, and an
// author who left Allowed hosts empty is held to them: an OpenAI key goes to
// OpenAI, never to the URL the node happens to name. The secret must not
// reach the server at all, so the request is refused before it is sent.
func TestHTTPRequestPredefinedCredentialIsHeldToItsTypesDefaultHosts(t *testing.T) {
	t.Parallel()
	called := false
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called = true
		_, _ = w.Write([]byte(`{}`))
	}))
	defer server.Close()
	resolver := &stubCredentials{credential: engine.Credential{
		ID: "cred-ai", Name: "OpenAI", Type: "openAiApi", Fields: map[string]string{"apiKey": "sk-test"},
	}}
	ir := httpNode(map[string]any{
		"method": "GET", "url": server.URL,
		"authentication": nodes.HTTPAuthPredefined, "nodeCredentialType": "openAiApi",
	})
	ir.Credentials = map[string]string{"openAiApi": "cred-ai"}
	_, err := nodes.NewHTTPExecutor(localPolicy()).Execute(context.Background(), ir, workflow.NodeInput{}, engine.Request{Credentials: resolver})
	if err == nil || !strings.Contains(err.Error(), "not allowed for host") || called {
		t.Fatalf("Execute() error = %v, server called = %v; want the OpenAI key refused for a host outside api.openai.com", err, called)
	}

	// The same holds in generic mode when the named generic type is not the
	// one attached: an error, never the attached credential of another type.
	ir.Parameters = map[string]any{
		"method": "GET", "url": server.URL,
		"authentication": nodes.HTTPAuthGeneric, "genericAuthType": "httpHeaderAuth",
	}
	ir.Credentials = map[string]string{"httpBearerAuth": "cred-bearer"}
	resolver.credential = engine.Credential{ID: "cred-bearer", Name: "Bearer", Type: "httpBearerAuth", Fields: map[string]string{"token": "t"}}
	_, err = nodes.NewHTTPExecutor(localPolicy()).Execute(context.Background(), ir, workflow.NodeInput{}, engine.Request{Credentials: resolver})
	if err == nil || called {
		t.Fatalf("Execute() error = %v, server called = %v; want no httpHeaderAuth credential reported", err, called)
	}
}

// The two types n8n's templates name most in Predefined Credential Type mode
// that KilasFlow lacked (template coverage regressed on them): GitHub signs
// with n8n's "token" header, Google Analytics with its OAuth access token.
func TestHTTPRequestSignsWithGitHubAndGoogleAnalyticsCredentials(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		typeID string
		fields map[string]string
		want   string
	}{
		{"githubApi", map[string]string{"accessToken": "ghp_1", "user": "octo"}, "token ghp_1"},
		{credentials.GoogleAnalyticsOAuthType, map[string]string{"access_token": "ya29.a", "expiry": "2999-01-01T00:00:00Z"}, "Bearer ya29.a"},
		{credentials.GoogleOAuth2Type, map[string]string{"access_token": "ya29.g", "expiry": "2999-01-01T00:00:00Z", "scope": "https://www.googleapis.com/auth/webmasters.readonly"}, "Bearer ya29.g"},
		{credentials.GoogleAdsOAuthType, map[string]string{"access_token": "ya29.ads", "expiry": "2999-01-01T00:00:00Z", "developerToken": "dev-1"}, "Bearer ya29.ads"},
		// A store on this machine, so plain http is allowed for the test.
		{"wooCommerceApi", map[string]string{"url": "http://127.0.0.1", "consumerKey": "ck_1", "consumerSecret": "cs_1"}, "Basic Y2tfMTpjc18x"},
	} {
		t.Run(test.typeID, func(t *testing.T) {
			t.Parallel()
			server, seen := authorizationEcho(t)
			resolver := &stubCredentials{credential: engine.Credential{
				ID: "cred-1", Name: "Account", Type: test.typeID, Fields: test.fields, AllowedDomains: []string{"127.0.0.1"},
			}}
			ir := httpNode(map[string]any{
				"method": "GET", "url": server.URL,
				"authentication": nodes.HTTPAuthPredefined, "nodeCredentialType": test.typeID,
			})
			ir.Credentials = map[string]string{test.typeID: "cred-1"}
			if _, err := nodes.NewHTTPExecutor(localPolicy()).Execute(context.Background(), ir, workflow.NodeInput{}, engine.Request{Credentials: resolver}); err != nil {
				t.Fatalf("Execute() error = %v", err)
			}
			if *seen != test.want {
				t.Fatalf("Authorization = %q, want %q", *seen, test.want)
			}
		})
	}
}

// A GitHub token is held to the API host its server field names: github.com's
// API by default, an Enterprise host when one is typed, and never both.
func TestAGitHubTokenStaysOnItsServersHost(t *testing.T) {
	t.Parallel()
	public := credentials.Record{Type: "githubApi", Fields: map[string]string{"accessToken": "t"}}
	if got := credentials.DefaultDomains(public); len(got) != 1 || got[0] != "api.github.com" {
		t.Fatalf("DefaultDomains() = %v, want api.github.com", got)
	}
	if public.AllowsHost("github.com") || public.AllowsHost("api.github.com.attacker.test") {
		t.Fatal("a github.com token is allowed off the API host")
	}
	enterprise := credentials.Record{Type: "githubApi", Fields: map[string]string{"accessToken": "t", "server": "https://git.example.test/api/v3"}}
	if !enterprise.AllowsHost("git.example.test") || enterprise.AllowsHost("api.github.com") {
		t.Fatalf("enterprise scope = %v, want its own host only", credentials.DefaultDomains(enterprise))
	}
}

// The service types n8n's templates sign HTTP Requests with most after GitHub
// (todoistApi, googlePalmApi, virusTotalApi, supabaseApi, zendeskApi,
// notionApi, cloudflareApi): the node sends exactly the headers the service
// reads, leaves the URL's query alone, and refuses a host outside the type's
// default scope before anything is sent.
func TestHTTPRequestSignsWithTheServiceCredentialTypes(t *testing.T) {
	t.Parallel()
	basic := "Basic " + base64.StdEncoding.EncodeToString([]byte("agent@acme.test/token:zd-1"))
	for _, test := range []struct {
		typeID  string
		fields  map[string]string
		headers map[string]string
	}{
		{"todoistApi", map[string]string{"apiKey": "td-1"}, map[string]string{"Authorization": "Bearer td-1"}},
		{"googlePalmApi", map[string]string{"apiKey": "AIza-1"}, map[string]string{"X-Goog-Api-Key": "AIza-1", "Authorization": ""}},
		{"virusTotalApi", map[string]string{"accessToken": "vt-1"}, map[string]string{"X-Apikey": "vt-1", "Authorization": ""}},
		// Signed exactly as the Supabase Vector Store signs: apikey always,
		// the bearer token only for a legacy JWT key.
		{"supabaseApi", map[string]string{"host": "https://proj.supabase.co", "serviceRole": "eyJhbGciOiJIUzI1NiJ9.eyJyb2xlIjoic2VydmljZV9yb2xlIn0.c2ln"},
			map[string]string{"Apikey": "eyJhbGciOiJIUzI1NiJ9.eyJyb2xlIjoic2VydmljZV9yb2xlIn0.c2ln", "Authorization": "Bearer eyJhbGciOiJIUzI1NiJ9.eyJyb2xlIjoic2VydmljZV9yb2xlIn0.c2ln"}},
		{"supabaseApi", map[string]string{"host": "https://proj.supabase.co", "serviceRole": "sb_secret_1"},
			map[string]string{"Apikey": "sb_secret_1", "Authorization": ""}},
		{"zendeskApi", map[string]string{"subdomain": "acme", "email": "agent@acme.test", "apiToken": "zd-1"}, map[string]string{"Authorization": basic}},
		{"notionApi", map[string]string{"apiKey": "ntn_1"}, map[string]string{"Authorization": "Bearer ntn_1", "Notion-Version": "2022-02-22"}},
		{"cloudflareApi", map[string]string{"apiToken": "cf-1"}, map[string]string{"Authorization": "Bearer cf-1"}},
	} {
		t.Run(test.typeID, func(t *testing.T) {
			t.Parallel()
			if !nodes.HTTPSignable(test.typeID) {
				t.Fatalf("HTTPSignable(%q) = false", test.typeID)
			}
			var (
				mu    sync.Mutex
				seen  http.Header
				query string
				calls int
			)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				mu.Lock()
				seen, query = r.Header.Clone(), r.URL.RawQuery
				calls++
				mu.Unlock()
				_, _ = w.Write([]byte(`{}`))
			}))
			defer server.Close()
			ir := httpNode(map[string]any{
				"method": "GET", "url": server.URL + "/v1/things?limit=5",
				"authentication": nodes.HTTPAuthPredefined, "nodeCredentialType": test.typeID,
			})
			ir.Credentials = map[string]string{test.typeID: "cred-1"}

			// Left at its type's default scope, the credential is refused for
			// the test server's host, and the server never hears from it.
			resolver := &stubCredentials{credential: engine.Credential{ID: "cred-1", Name: "Account", Type: test.typeID, Fields: test.fields}}
			_, err := nodes.NewHTTPExecutor(localPolicy()).Execute(context.Background(), ir, workflow.NodeInput{}, engine.Request{Credentials: resolver})
			mu.Lock()
			refusedCalls := calls
			mu.Unlock()
			if err == nil || !strings.Contains(err.Error(), "not allowed for host") || refusedCalls != 0 {
				t.Fatalf("Execute() outside the default scope = %v (calls %d), want it refused before sending", err, refusedCalls)
			}

			resolver.credential.AllowedDomains = []string{"127.0.0.1"}
			if _, err := nodes.NewHTTPExecutor(localPolicy()).Execute(context.Background(), ir, workflow.NodeInput{}, engine.Request{Credentials: resolver}); err != nil {
				t.Fatalf("Execute() error = %v", err)
			}
			mu.Lock()
			for name, want := range test.headers {
				if got := seen.Get(name); got != want {
					t.Errorf("%s = %q, want %q", name, got, want)
				}
			}
			if query != "limit=5" {
				t.Errorf("query = %q, want the node's own query alone", query)
			}
			mu.Unlock()

			// Allowed by scope but over plain http to a host off this
			// machine: refused, because the secret would cross unencrypted.
			resolver.credential.AllowedDomains = []string{"api.example.test"}
			ir.Parameters["url"] = "http://api.example.test/v1/things"
			_, err = nodes.NewHTTPExecutor(localPolicy()).Execute(context.Background(), ir, workflow.NodeInput{}, engine.Request{Credentials: resolver})
			if err == nil || !strings.Contains(err.Error(), "only over https://") {
				t.Fatalf("Execute() over http = %v, want it refused", err)
			}
		})
	}
}
