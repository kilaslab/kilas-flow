package nodes_test

// The LinkedIn node against an in-process stand-in for LinkedIn's API. The
// stand-in answers as LinkedIn does: the OpenID userinfo names the member, the
// Images API hands out an upload address and an image URN, an upload takes the
// raw bytes, and a new post is answered 201 with its URN in x-restli-id and
// no body.

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/safehttp"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

const linkedInToken = "li-token-8c1f2e"

type linkedInSeen struct {
	Method string
	Path   string
	Query  string
	Header http.Header
	Body   []byte
}

type linkedInStub struct {
	*httptest.Server
	mu       sync.Mutex
	seen     []linkedInSeen
	answer   func(seen linkedInSeen) (int, http.Header, string)
	uploadTo string
}

func newLinkedInStub(t *testing.T) *linkedInStub {
	t.Helper()
	stub := &linkedInStub{}
	stub.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		seen := linkedInSeen{Method: r.Method, Path: r.URL.Path, Query: r.URL.RawQuery, Header: r.Header.Clone(), Body: body}
		stub.mu.Lock()
		stub.seen = append(stub.seen, seen)
		answer := stub.answer
		stub.mu.Unlock()
		if r.Header.Get("Authorization") != "Bearer "+linkedInToken {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = io.WriteString(w, `{"status":401,"serviceErrorCode":65600,"code":"INVALID_ACCESS_TOKEN","message":"Invalid access token"}`)
			return
		}
		status, header, text := 0, http.Header{}, ""
		if answer != nil {
			status, header, text = answer(seen)
		}
		if status == 0 {
			status, header, text = stub.linkedIn(seen)
		}
		for key, values := range header {
			for _, value := range values {
				w.Header().Add(key, value)
			}
		}
		w.WriteHeader(status)
		_, _ = io.WriteString(w, text)
	}))
	stub.uploadTo = stub.URL + "/dms-uploads/img-1"
	t.Cleanup(stub.Close)
	return stub
}

// linkedIn is the stand-in's own behaviour; an answer function returning a
// zero status falls through to it.
func (stub *linkedInStub) linkedIn(seen linkedInSeen) (int, http.Header, string) {
	switch {
	case seen.Method == http.MethodGet && seen.Path == "/v2/userinfo":
		return http.StatusOK, http.Header{"Content-Type": {"application/json"}}, `{"sub":"Ab3_x-9","name":"Ada Lovelace"}`
	case seen.Method == http.MethodPost && seen.Path == "/rest/images" && seen.Query == "action=initializeUpload":
		encoded, _ := json.Marshal(stub.uploadTo)
		return http.StatusOK, http.Header{"Content-Type": {"application/json"}},
			`{"value":{"uploadUrlExpiresAt":1,"uploadUrl":` + string(encoded) + `,"image":"urn:li:image:C4E10AQ"}}`
	case seen.Method == http.MethodPut && strings.HasPrefix(seen.Path, "/dms-uploads/"):
		return http.StatusCreated, nil, ""
	case seen.Method == http.MethodPost && seen.Path == "/rest/posts":
		return http.StatusCreated, http.Header{"X-Restli-Id": {"urn:li:share:7001"}}, ""
	}
	return http.StatusNotFound, nil, `{"status":404,"message":"no such resource"}`
}

func (stub *linkedInStub) received() []linkedInSeen {
	stub.mu.Lock()
	defer stub.mu.Unlock()
	return append([]linkedInSeen(nil), stub.seen...)
}

func (stub *linkedInStub) policy(t *testing.T) safehttp.Policy {
	t.Helper()
	policy := safehttp.DefaultPolicy()
	policy.AllowedPrivateEndpoints = []string{strings.TrimPrefix(stub.URL, "http://")}
	return policy
}

func (stub *linkedInStub) executor(t *testing.T) *nodes.LinkedInExecutor {
	t.Helper()
	return nodes.NewLinkedInExecutorAt(stub.policy(t), stub.URL, stub.URL)
}

func (stub *linkedInStub) request(t *testing.T) engine.Request {
	t.Helper()
	return engine.Request{
		Credentials: chatCredentials{"cred": engine.Credential{
			Name: "LinkedIn account", Type: nodes.LinkedInCredentialType,
			Fields: map[string]string{"accessToken": linkedInToken}, AllowedDomains: []string{httptestHost(stub.URL)},
		}},
		Binaries:     binaryStore(t),
		ScrubSecrets: func(text string) string { return strings.ReplaceAll(text, linkedInToken, "[redacted]") },
	}
}

func linkedInIR(parameters map[string]any) workflow.IRNode {
	return workflow.IRNode{
		ID: "li", Name: "LinkedIn", Type: nodes.LinkedInNodeType, TypeVersion: workflow.V(1),
		Parameters: parameters, Credentials: map[string]string{nodes.LinkedInCredentialType: "cred"},
	}
}

func decodedBody(t *testing.T, seen linkedInSeen) map[string]any {
	t.Helper()
	var body map[string]any
	if err := json.Unmarshal(seen.Body, &body); err != nil {
		t.Fatalf("%s %s body %q is not JSON: %v", seen.Method, seen.Path, seen.Body, err)
	}
	return body
}

// postBody is the body LinkedIn's Posts API expects for an author, text,
// visibility and content (nil for text alone).
func postBody(author, commentary, visibility string, content map[string]any) map[string]any {
	body := map[string]any{
		"author": author, "commentary": commentary, "visibility": visibility, "lifecycleState": "PUBLISHED",
		"distribution": map[string]any{"feedDistribution": "MAIN_FEED", "targetEntities": []any{}, "thirdPartyDistributionChannels": []any{}},
	}
	if content != nil {
		body["content"] = content
	}
	return body
}

func itemWithImage(t *testing.T, request engine.Request, field string, contents []byte) workflow.NodeInput {
	t.Helper()
	reference, err := request.Binaries.Put("photo.png", "image/png", bytes.NewReader(contents))
	if err != nil {
		t.Fatalf("Put() error = %v", err)
	}
	return workflow.NodeInput{"main": {{JSON: map[string]any{"caption": "Launch day"}, Binary: map[string]workflow.BinaryRef{field: reference}}}}
}

func checkAPIHeaders(t *testing.T, seen linkedInSeen, version string) {
	t.Helper()
	for header, want := range map[string]string{
		"Authorization": "Bearer " + linkedInToken, "Linkedin-Version": version, "X-Restli-Protocol-Version": "2.0.0",
	} {
		if got := seen.Header.Get(header); got != want {
			t.Errorf("%s %s header %s = %q, want %q", seen.Method, seen.Path, header, got, want)
		}
	}
}

// The corpus's shape: a person post with text and nothing else, the person
// left to the token. The member is read from userinfo, the text's markup
// characters are escaped and its hashtag kept, and the post's URN comes back
// as n8n gives it.
func TestLinkedInPostsTextAsTheTokensMember(t *testing.T) {
	t.Parallel()
	stub := newLinkedInStub(t)
	output, err := stub.executor(t).Execute(context.Background(),
		linkedInIR(map[string]any{"text": "Ship it (today) @team #launch_day *now*"}), oneItem(), stub.request(t))
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	seen := stub.received()
	if len(seen) != 2 || seen[0].Path != "/v2/userinfo" || seen[1].Path != "/rest/posts" || seen[1].Method != http.MethodPost {
		t.Fatalf("requests = %v, want userinfo then one post", seen)
	}
	checkAPIHeaders(t, seen[0], nodes.LinkedInAPIVersion)
	checkAPIHeaders(t, seen[1], nodes.LinkedInAPIVersion)
	if got := seen[1].Header.Get("Content-Type"); got != "application/json" {
		t.Errorf("post Content-Type = %q", got)
	}
	want := postBody("urn:li:person:Ab3_x-9", `Ship it \(today\) \@team #launch\_day \*now\*`, "PUBLIC", nil)
	if got := decodedBody(t, seen[1]); !reflect.DeepEqual(got, want) {
		t.Errorf("post body = %#v\nwant %#v", got, want)
	}
	if len(output) != 1 || len(output[0]) != 1 || !reflect.DeepEqual(output[0][0].JSON, map[string]any{"urn": "urn:li:share:7001"}) {
		t.Errorf("output = %#v, want the post's URN", output)
	}
}

// A named person is posted as without asking LinkedIn who the token is, as an
// ID or a URN, with the visibility chosen; an organization is posted as by
// its number or URN, always in public, as n8n does.
func TestLinkedInBuildsTheAuthorFromPersonOrOrganization(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name       string
		parameters map[string]any
		author     string
		visibility string
	}{
		{"person ID", map[string]any{"person": "Zx9", "additionalFields": map[string]any{"visibility": "CONNECTIONS"}}, "urn:li:person:Zx9", "CONNECTIONS"},
		{"person URN", map[string]any{"postAs": "person", "person": "urn:li:person:Zx9"}, "urn:li:person:Zx9", "PUBLIC"},
		{"organization ID", map[string]any{"postAs": "organization", "organization": "1234567",
			"additionalFields": map[string]any{"visibility": "CONNECTIONS"}}, "urn:li:organization:1234567", "PUBLIC"},
		{"organization URN", map[string]any{"postAs": "organization", "organization": " urn:li:organization:42 ", "authentication": "communityManagement"},
			"urn:li:organization:42", "PUBLIC"},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			stub := newLinkedInStub(t)
			test.parameters["text"] = "Hello"
			if _, err := stub.executor(t).Execute(context.Background(), linkedInIR(test.parameters), oneItem(), stub.request(t)); err != nil {
				t.Fatalf("Execute() error = %v", err)
			}
			seen := stub.received()
			if len(seen) != 1 || seen[0].Path != "/rest/posts" {
				t.Fatalf("requests = %v, want the post alone", seen)
			}
			if got := decodedBody(t, seen[0]); !reflect.DeepEqual(got, postBody(test.author, "Hello", test.visibility, nil)) {
				t.Errorf("post body = %#v, want author %s visibility %s", got, test.author, test.visibility)
			}
		})
	}
}

// A file that an expression was to name and did not is not the one under data, which
// would be posted for everybody to see.
func TestLinkedInPostsNoOtherImageThanTheOneNamed(t *testing.T) {
	t.Parallel()
	stub := newLinkedInStub(t)
	request := stub.request(t)
	_, err := stub.executor(t).Execute(context.Background(), linkedInIR(map[string]any{
		"postAs": "organization", "organization": "777", "text": "News", "shareMediaCategory": "IMAGE", "binaryPropertyName": "={{ $json.missing }}",
	}), itemWithImage(t, request, "data", []byte("another")), request)
	if err == nil || !strings.Contains(err.Error(), "binaryPropertyName is an expression that came out empty") || len(stub.received()) != 0 {
		t.Errorf("error = %v after %d requests, want the field named and nothing sent", err, len(stub.received()))
	}
}

// An image post asks for an upload owned by the author, puts the item's bytes
// at the address LinkedIn handed out with the file's type and the token, and
// names the returned image in the post with its title.
func TestLinkedInUploadsTheImageThenPostsIt(t *testing.T) {
	t.Parallel()
	stub := newLinkedInStub(t)
	request := stub.request(t)
	image := []byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a, 0x00, 0x01, 0xfe}
	input := itemWithImage(t, request, "picture", image)
	parameters := map[string]any{
		"postAs": "organization", "organization": "777", "text": "={{ $json.caption }}", "shareMediaCategory": "IMAGE",
		"binaryPropertyName": "picture", "additionalFields": map[string]any{"title": "Our new office"},
	}
	output, err := stub.executor(t).Execute(context.Background(), linkedInIR(parameters), input, request)
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	seen := stub.received()
	if len(seen) != 3 {
		t.Fatalf("requests = %v, want initializeUpload, the upload and the post", seen)
	}
	if seen[0].Method != http.MethodPost || seen[0].Path != "/rest/images" || seen[0].Query != "action=initializeUpload" {
		t.Errorf("first request = %s %s?%s", seen[0].Method, seen[0].Path, seen[0].Query)
	}
	checkAPIHeaders(t, seen[0], nodes.LinkedInAPIVersion)
	if got := decodedBody(t, seen[0]); !reflect.DeepEqual(got, map[string]any{"initializeUploadRequest": map[string]any{"owner": "urn:li:organization:777"}}) {
		t.Errorf("initializeUpload body = %#v", got)
	}
	if seen[1].Method != http.MethodPut || seen[1].Path != "/dms-uploads/img-1" || !bytes.Equal(seen[1].Body, image) {
		t.Errorf("upload = %s %s %v, want the image's bytes put at the handed-out address", seen[1].Method, seen[1].Path, seen[1].Body)
	}
	if seen[1].Header.Get("Content-Type") != "image/png" || seen[1].Header.Get("Authorization") != "Bearer "+linkedInToken {
		t.Errorf("upload headers = %v", seen[1].Header)
	}
	want := postBody("urn:li:organization:777", "Launch day", "PUBLIC",
		map[string]any{"media": map[string]any{"id": "urn:li:image:C4E10AQ", "title": "Our new office"}})
	if got := decodedBody(t, seen[2]); !reflect.DeepEqual(got, want) {
		t.Errorf("post body = %#v\nwant %#v", got, want)
	}
	if output[0][0].JSON["urn"] != "urn:li:share:7001" {
		t.Errorf("output = %#v", output[0][0].JSON)
	}
}

// An article post carries its link, title and description, and a thumbnail
// from the item is uploaded first and named as the article's thumbnail.
func TestLinkedInPostsAnArticleWithItsThumbnail(t *testing.T) {
	t.Parallel()
	stub := newLinkedInStub(t)
	request := stub.request(t)
	thumb := []byte("thumbnail-bytes")
	input := itemWithImage(t, request, "thumb", thumb)
	parameters := map[string]any{
		"person": "Zx9", "text": "Read this", "shareMediaCategory": "ARTICLE",
		"additionalFields": map[string]any{
			"originalUrl": "https://blog.example.com/post-1", "title": "Post one", "description": "What we learned",
			"thumbnailBinaryPropertyName": "thumb",
		},
	}
	if _, err := stub.executor(t).Execute(context.Background(), linkedInIR(parameters), input, request); err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	seen := stub.received()
	if len(seen) != 3 || !bytes.Equal(seen[1].Body, thumb) {
		t.Fatalf("requests = %v, want initializeUpload, the thumbnail upload and the post", seen)
	}
	if got := decodedBody(t, seen[0]); !reflect.DeepEqual(got, map[string]any{"initializeUploadRequest": map[string]any{"owner": "urn:li:person:Zx9"}}) {
		t.Errorf("initializeUpload body = %#v", got)
	}
	want := postBody("urn:li:person:Zx9", "Read this", "PUBLIC", map[string]any{"article": map[string]any{
		"source": "https://blog.example.com/post-1", "title": "Post one", "description": "What we learned", "thumbnail": "urn:li:image:C4E10AQ",
	}})
	if got := decodedBody(t, seen[2]); !reflect.DeepEqual(got, want) {
		t.Errorf("post body = %#v\nwant %#v", got, want)
	}

	// Without a thumbnail field nothing is uploaded, and empty fields are
	// left out.
	bare := newLinkedInStub(t)
	parameters["additionalFields"] = map[string]any{"originalUrl": "http://example.com/a", "title": ""}
	if _, err := bare.executor(t).Execute(context.Background(), linkedInIR(parameters), oneItem(), bare.request(t)); err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	seen = bare.received()
	if len(seen) != 1 {
		t.Fatalf("requests = %v, want the post alone", seen)
	}
	want = postBody("urn:li:person:Zx9", "Read this", "PUBLIC", map[string]any{"article": map[string]any{"source": "http://example.com/a"}})
	if got := decodedBody(t, seen[0]); !reflect.DeepEqual(got, want) {
		t.Errorf("post body = %#v\nwant %#v", got, want)
	}
}

// The token goes to an upload address only when it is https on linkedin.com
// or licdn.com. Anything else LinkedIn's answer named is refused before a byte
// or the token is sent, and no post is made.
func TestLinkedInRefusesAnUploadAddressOffLinkedIn(t *testing.T) {
	t.Parallel()
	var elsewhere sync.Map
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		elsewhere.Store(r.URL.Path, r.Header.Get("Authorization"))
		w.WriteHeader(http.StatusCreated)
	}))
	t.Cleanup(other.Close)
	for _, address := range []string{
		other.URL + "/dms-uploads/img-1",
		"https://uploads.example.com/dms-uploads/img-1",
		"http://www.linkedin.com/dms-uploads/img-1",
		"https://www.linkedin.com.evil.test/dms-uploads/img-1",
		"https://evillinkedin.com/dms-uploads/img-1",
		"https://user:pass@www.linkedin.com/dms-uploads/img-1",
		"https://www.linkedin.com:8443/dms-uploads/img-1",
	} {
		t.Run(address, func(t *testing.T) {
			t.Parallel()
			stub := newLinkedInStub(t)
			stub.uploadTo = address
			request := stub.request(t)
			input := itemWithImage(t, request, "data", []byte("img"))
			_, err := stub.executor(t).Execute(context.Background(),
				linkedInIR(map[string]any{"person": "Zx9", "text": "x", "shareMediaCategory": "IMAGE"}), input, request)
			if err == nil || !strings.Contains(err.Error(), "the token is not sent there") {
				t.Fatalf("Execute() error = %v, want the upload address refused", err)
			}
			if seen := stub.received(); len(seen) != 1 {
				t.Errorf("requests = %v, want only initializeUpload", seen)
			}
		})
	}
	elsewhere.Range(func(key, value any) bool {
		t.Errorf("the other server received %v with Authorization %v", key, value)
		return true
	})

	for _, address := range []string{
		"https://www.linkedin.com/dms-uploads/sp/v2/D4E10AQ/uploaded-image/0?ca=vector_feedshare",
		"https://api.linkedin.com/mediaUpload/C5522AQ/feedshare-uploadedImage/0",
		"https://media.licdn.com/upload/1",
		"https://www.linkedin.com:443/dms-uploads/1",
	} {
		if err := nodes.NewLinkedInExecutor(safehttp.DefaultPolicy()).CheckUploadAddress(address); err != nil {
			t.Errorf("CheckUploadAddress(%q) = %v, want LinkedIn's own upload host accepted", address, err)
		}
	}
}

// A refusal names LinkedIn's status, code and message with a hint the author
// can act on, and never the token.
func TestLinkedInMapsRefusals(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name   string
		status int
		body   string
		want   []string
	}{
		{"expired token", 401, `{"status":401,"code":"EXPIRED_ACCESS_TOKEN","message":"The token used in the request has expired"}`,
			[]string{"answered 401 when creating the post", "EXPIRED_ACCESS_TOKEN: The token used in the request has expired", "60 days"}},
		{"missing scope", 403, `{"status":403,"serviceErrorCode":100,"code":"ACCESS_DENIED","message":"Not enough permissions to access: partnerApiPostsExternal.CREATE.20260401"}`,
			[]string{"answered 403", "Not enough permissions", "w_organization_social"}},
		{"retired version", 426, `{"status":426,"code":"NONEXISTENT_VERSION","message":"Requested version 20240101 is not active"}`,
			[]string{"answered 426", "NONEXISTENT_VERSION", "set a newer one in LinkedIn API version"}},
		{"duplicate", 422, `{"status":422,"message":"Content is a duplicate of urn:li:share:1 ` + linkedInToken + `"}`,
			[]string{"answered 422", "duplicate", "[redacted]"}},
		{"rate limited", 429, `not json`, []string{"answered 429", "not json", "rate limit"}},
		{"redirect", 302, ``, []string{"answered 302", "does not follow"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			stub := newLinkedInStub(t)
			stub.answer = func(seen linkedInSeen) (int, http.Header, string) {
				if seen.Path == "/rest/posts" {
					return test.status, http.Header{"Location": {stub.URL + "/elsewhere"}}, test.body
				}
				return 0, nil, ""
			}
			_, err := stub.executor(t).Execute(context.Background(), linkedInIR(map[string]any{"person": "Zx9", "text": "x"}), oneItem(), stub.request(t))
			if err == nil {
				t.Fatal("Execute() = nil, want the refusal")
			}
			for _, want := range test.want {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("error = %v, want it to mention %q", err, want)
				}
			}
			if strings.Contains(err.Error(), linkedInToken) {
				t.Errorf("error carries the token: %v", err)
			}
			if seen := stub.received(); len(seen) != 1 {
				t.Errorf("requests = %d, want one post and no redirect followed", len(seen))
			}
		})
	}

	// A failed upload is reported as the upload, and the post is not made.
	stub := newLinkedInStub(t)
	stub.answer = func(seen linkedInSeen) (int, http.Header, string) {
		if seen.Method == http.MethodPut {
			return http.StatusBadRequest, nil, `{"message":"bad image"}`
		}
		return 0, nil, ""
	}
	request := stub.request(t)
	_, err := stub.executor(t).Execute(context.Background(),
		linkedInIR(map[string]any{"person": "Zx9", "text": "x", "shareMediaCategory": "IMAGE"}), itemWithImage(t, request, "data", []byte("i")), request)
	if err == nil || !strings.Contains(err.Error(), "answered 400 when uploading the image: bad image") {
		t.Errorf("Execute() error = %v, want the upload's refusal", err)
	}
	if seen := stub.received(); len(seen) != 2 {
		t.Errorf("requests = %d, want no post after a failed upload", len(seen))
	}
}

// What the node refuses before anything is posted.
func TestLinkedInRefusesBeforePosting(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name       string
		parameters map[string]any
		want       string
	}{
		{"empty text", map[string]any{"person": "Zx9", "text": "  "}, "the post's text is empty"},
		{"text an expression emptied", map[string]any{"person": "Zx9", "text": "={{ $json.missing }}"}, "the post's text is empty"},
		{"no image field", map[string]any{"person": "Zx9", "text": "x", "shareMediaCategory": "IMAGE"}, `no binary field "data"`},
		{"article without its URL", map[string]any{"person": "Zx9", "text": "x", "shareMediaCategory": "ARTICLE"}, "needs its Original URL"},
		{"article URL not http", map[string]any{"person": "Zx9", "text": "x", "shareMediaCategory": "ARTICLE",
			"additionalFields": map[string]any{"originalUrl": "javascript:alert(1)"}}, "not an http or https address"},
		{"organization not a number", map[string]any{"postAs": "organization", "organization": "acme", "text": "x"}, "is not an organization ID"},
		{"no organization", map[string]any{"postAs": "organization", "text": "x"}, "organization to post as is empty"},
		{"person with a path", map[string]any{"person": "../me", "text": "x"}, "is not a LinkedIn member ID"},
		{"visibility unknown", map[string]any{"person": "Zx9", "text": "x", "additionalFields": map[string]any{"visibility": "LOGGED_IN"}}, `visibility "LOGGED_IN"`},
		{"api version malformed", map[string]any{"person": "Zx9", "text": "x", "apiVersion": "2026-04"}, `apiVersion "2026-04"`},
		{"api version month 13", map[string]any{"person": "Zx9", "text": "x", "apiVersion": "202613"}, `apiVersion "202613"`},
		{"operation not run", map[string]any{"person": "Zx9", "text": "x", "operation": "delete"}, `operation "delete" is not supported`},
		{"media category not run", map[string]any{"person": "Zx9", "text": "x", "shareMediaCategory": "VIDEO"}, `shareMediaCategory "VIDEO"`},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			stub := newLinkedInStub(t)
			_, err := stub.executor(t).Execute(context.Background(), linkedInIR(test.parameters), oneItem(), stub.request(t))
			if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("Execute() error = %v, want %q", err, test.want)
			}
			if seen := stub.received(); len(seen) != 0 {
				t.Errorf("requests = %v, want none", seen)
			}
		})
	}
}

// The text is resolved per item, a userinfo refusal names what to set, and an
// API version the node names is the header sent.
func TestLinkedInResolvesPerItemAndHonoursTheAPIVersion(t *testing.T) {
	t.Parallel()
	stub := newLinkedInStub(t)
	input := workflow.NodeInput{"main": {{JSON: map[string]any{"line": "one"}}, {JSON: map[string]any{"line": "two"}}}}
	output, err := stub.executor(t).Execute(context.Background(),
		linkedInIR(map[string]any{"person": "Zx9", "text": "={{ $json.line }}", "apiVersion": "202611"}), input, stub.request(t))
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	seen := stub.received()
	if len(seen) != 2 || len(output[0]) != 2 {
		t.Fatalf("requests = %d, outputs = %d, want one post per item", len(seen), len(output[0]))
	}
	for index, want := range []string{"one", "two"} {
		checkAPIHeaders(t, seen[index], "202611")
		if got := decodedBody(t, seen[index])["commentary"]; got != want {
			t.Errorf("item %d commentary = %v, want %q", index, got, want)
		}
	}

	refused := newLinkedInStub(t)
	refused.answer = func(seen linkedInSeen) (int, http.Header, string) {
		if seen.Path == "/v2/userinfo" {
			return http.StatusForbidden, nil, `{"status":403,"message":"Not enough permissions to access: userinfo.GET.NO_VERSION"}`
		}
		return 0, nil, ""
	}
	_, err = refused.executor(t).Execute(context.Background(), linkedInIR(map[string]any{"text": "x"}), oneItem(), refused.request(t))
	if err == nil || !strings.Contains(err.Error(), "set Person ID to skip this") {
		t.Errorf("Execute() error = %v, want the userinfo refusal to say to set the person", err)
	}
	if seen := refused.received(); len(seen) != 1 {
		t.Errorf("requests = %d, want no post after the member could not be read", len(seen))
	}
}

// The validator refuses fixed values the node does not run and leaves
// expressions to the run.
func TestLinkedInValidatesItsParameters(t *testing.T) {
	t.Parallel()
	catalog := node.NewRegistry()
	if err := nodes.RegisterAll(catalog); err != nil {
		t.Fatalf("RegisterAll() error = %v", err)
	}
	definition, found := catalog.Lookup(nodes.LinkedInNodeType, workflow.V(1))
	if !found || definition.Validate == nil {
		t.Fatal("the LinkedIn node is not registered with a validator")
	}
	for _, parameters := range []map[string]any{
		{"text": "x"},
		{"postAs": "organization", "organization": "={{ $json.org }}", "shareMediaCategory": "IMAGE"},
		{"shareMediaCategory": "={{ $json.kind }}", "apiVersion": "202604.01"},
		{"apiVersion": "202601"},
		{"apiVersion": "202612"},
	} {
		if err := definition.Validate(workflow.Node{Parameters: parameters}); err != nil {
			t.Errorf("Validate(%v) = %v, want it accepted", parameters, err)
		}
	}
	for _, test := range []struct {
		parameters map[string]any
		want       string
	}{
		{map[string]any{"resource": "comment"}, `resource "comment" is not supported`},
		{map[string]any{"postAs": "organization"}, "organization is required"},
		{map[string]any{"apiVersion": "v2"}, `apiVersion "v2"`},
		{map[string]any{"apiVersion": "202613"}, `apiVersion "202613"`},
		{map[string]any{"apiVersion": "202699"}, `apiVersion "202699"`},
		{map[string]any{"apiVersion": "202600"}, `apiVersion "202600"`},
		{map[string]any{"apiVersion": "202613.01"}, `apiVersion "202613.01"`},
		{map[string]any{"additionalFields": map[string]any{"visibility": "LOGGED_IN"}}, `visibility "LOGGED_IN"`},
	} {
		if err := definition.Validate(workflow.Node{Parameters: test.parameters}); err == nil || !strings.Contains(err.Error(), test.want) {
			t.Errorf("Validate(%v) = %v, want %q", test.parameters, err, test.want)
		}
	}
}

// Every character LinkedIn's little text format reserves is escaped with a
// backslash on its own, so it shows as typed; a # that opens a word is left
// as the hashtag it is, and any other # is escaped.
func TestLinkedInLittleTextEscapesEachReservedCharacter(t *testing.T) {
	t.Parallel()
	for _, char := range []string{"|", "{", "}", "@", "[", "]", "(", ")", "<", ">", "\\", "*", "_", "~"} {
		if got, want := nodes.LinkedInLittleText("a"+char+"b"), "a\\"+char+"b"; got != want {
			t.Errorf("LinkedInLittleText(%q) = %q, want %q", "a"+char+"b", got, want)
		}
	}
	for _, test := range []struct{ text, want string }{
		{"#launch", "#launch"},
		{"Go #2026 now", "Go #2026 now"},
		{"(#tag)", "\\(#tag\\)"},
		{"#café", "#café"},
		{"#", "\\#"},
		{"# heading", "\\# heading"},
		{"C# and F#", "C\\# and F\\#"},
		{"issue#42", "issue\\#42"},
		{"##double", "\\##double"},
		{"#!", "\\#!"},
		{"a\\#b", "a\\\\#b"}, // the backslash shows as typed; the # after it opens a hashtag
	} {
		if got := nodes.LinkedInLittleText(test.text); got != test.want {
			t.Errorf("LinkedInLittleText(%q) = %q, want %q", test.text, got, test.want)
		}
	}
}
