package nodes_test

// FEAT-gt1dor: Embeddings AWS Bedrock and Embeddings Google Vertex. The fakes
// check what the providers check: Bedrock's recomputes the signature from the
// request as it arrived, with its own reading of the algorithm, and Vertex's
// accepts only a token Google's fake issued for an assertion whose signature it
// verified. Nothing here has met a real AWS or Google account.

import (
	"context"
	"crypto"
	"crypto/hmac"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/ai"
	"github.com/kilaslab/kilas-flow/internal/credentials"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/safehttp"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

const (
	bedrockSecret = "wJalrXUtnFEMI/K7MDENG+bPxRfiCYEXAMPLEKEY"
	bedrockToken  = "IQoJb3JpZ2luX2VjEXAMPLE//token+with/slashes=="
	titanV2       = "amazon.titan-embed-text-v2:0"
)

var signingTime = time.Date(2026, 12, 22, 23, 59, 59, 0, time.UTC)

// cloudCall is one request a fake cloud API accepted or refused.
type cloudCall struct {
	host, path string
	header     http.Header
	body       map[string]any
}

// fakeCloud answers every address, behind the redirect rules of the client the
// server uses.
type fakeCloud struct {
	server *httptest.Server
	mu     sync.Mutex
	calls  []cloudCall
}

func (cloud *fakeCloud) recorded() []cloudCall {
	cloud.mu.Lock()
	defer cloud.mu.Unlock()
	return append([]cloudCall(nil), cloud.calls...)
}

func (cloud *fakeCloud) client() *http.Client {
	target, _ := url.Parse(cloud.server.URL)
	client := safehttp.NewClient(safehttp.DefaultPolicy())
	client.Transport = rewritingTransport{target: target}
	return client
}

func newFakeCloud(t *testing.T, respond func(w http.ResponseWriter, call cloudCall, raw []byte)) *fakeCloud {
	t.Helper()
	cloud := &fakeCloud{}
	cloud.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		sent, err := url.Parse(r.Header.Get("X-Original-Url"))
		if err != nil {
			t.Errorf("original URL: %v", err)
		}
		// The path is the request line's own text: what the provider signs.
		call := cloudCall{host: sent.Host, path: r.RequestURI, header: r.Header.Clone()}
		call.header.Del("X-Original-Url")
		_ = json.Unmarshal(raw, &call.body)
		cloud.mu.Lock()
		cloud.calls = append(cloud.calls, call)
		cloud.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		respond(w, call, raw)
	}))
	t.Cleanup(cloud.server.Close)
	return cloud
}

// checkSigV4 recomputes a request's signature and answers why it is wrong, or
// "". It shares no code with the signer.
func checkSigV4(call cloudCall, raw []byte, region, service string) string {
	fields := map[string]string{}
	rest, ok := strings.CutPrefix(call.header.Get("Authorization"), "AWS4-HMAC-SHA256 ")
	if !ok {
		return "no AWS4-HMAC-SHA256 authorization"
	}
	for _, part := range strings.Split(rest, ", ") {
		name, value, _ := strings.Cut(part, "=")
		fields[name] = value
	}
	stamp := call.header.Get("X-Amz-Date")
	if len(stamp) != 16 {
		return "no X-Amz-Date"
	}
	scope := stamp[:8] + "/" + region + "/" + service + "/aws4_request"
	if fields["Credential"] != "AKIDEXAMPLE/"+scope {
		return "credential is " + fields["Credential"] + ", want scope " + scope
	}
	names := strings.Split(fields["SignedHeaders"], ";")
	if !sort.StringsAreSorted(names) {
		return "signed headers are not sorted"
	}
	for _, needed := range []string{"host", "content-type", "x-amz-date"} {
		if !strings.Contains(";"+fields["SignedHeaders"]+";", ";"+needed+";") {
			return needed + " is not signed"
		}
	}
	if call.header.Get("X-Amz-Security-Token") != "" && !strings.Contains(fields["SignedHeaders"], "x-amz-security-token") {
		return "the session token is not signed"
	}
	headers := ""
	for _, name := range names {
		value := call.header.Get(name)
		if name == "host" {
			value = call.host
		}
		headers += name + ":" + value + "\n"
	}
	encode := func(text string) string {
		out := ""
		for _, char := range []byte(text) {
			if strings.ContainsRune("ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-._~/", rune(char)) {
				out += string(char)
			} else {
				out += fmt.Sprintf("%%%02X", char)
			}
		}
		return out
	}
	digest := func(content string) string {
		sum := sha256.Sum256([]byte(content))
		return hex.EncodeToString(sum[:])
	}
	canonical := "POST\n" + encode(call.path) + "\n\n" + headers + "\n" + fields["SignedHeaders"] + "\n" + digest(string(raw))
	key := []byte("AWS4" + bedrockSecret)
	for _, step := range []string{stamp[:8], region, service, "aws4_request", "AWS4-HMAC-SHA256\n" + stamp + "\n" + scope + "\n" + digest(canonical)} {
		mac := hmac.New(sha256.New, key)
		mac.Write([]byte(step))
		key = mac.Sum(nil)
	}
	if hex.EncodeToString(key) != fields["Signature"] {
		return "the signature does not match"
	}
	return ""
}

// bedrockAnswer answers InvokeModel for Titan and Cohere, whose vectors start
// with the text's own number so an order mix-up shows, after checking the
// signature as AWS would.
func bedrockAnswer(region string) func(w http.ResponseWriter, call cloudCall, raw []byte) {
	return func(w http.ResponseWriter, call cloudCall, raw []byte) {
		if wrong := checkSigV4(call, raw, region, "bedrock"); wrong != "" {
			w.WriteHeader(http.StatusForbidden)
			_ = json.NewEncoder(w).Encode(map[string]any{"message": "SignatureDoesNotMatch: " + wrong})
			return
		}
		if text, titan := call.body["inputText"].(string); titan {
			_ = json.NewEncoder(w).Encode(map[string]any{"embedding": numbered(text), "inputTextTokenCount": 3})
			return
		}
		texts, _ := call.body["texts"].([]any)
		vectors := make([][]float64, len(texts))
		for index, text := range texts {
			vectors[index] = numbered(fmt.Sprint(text))
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"id": "e", "response_type": "embeddings_floats", "embeddings": vectors, "texts": texts})
	}
}

// numbered is the vector of a text that ends in its number.
func numbered(text string) []float64 {
	number := 0
	_, _ = fmt.Sscanf(text[strings.LastIndex(text, " ")+1:], "%d", &number)
	return []float64{float64(number), 1, -1}
}

func inOrder(t *testing.T, vectors [][]float64, count int) {
	t.Helper()
	if len(vectors) != count {
		t.Fatalf("%d vectors, want %d", len(vectors), count)
	}
	for index, vector := range vectors {
		if len(vector) != 3 || vector[0] != float64(index) {
			t.Fatalf("vector %d = %v, want the one for text %d", index, vector, index)
		}
	}
}

func noWait(context.Context, time.Duration) error { return nil }

func (cloud *fakeCloud) bedrock() *nodes.EmbeddingsExecutor {
	return nodes.NewEmbeddingsExecutorWithClientForTest(safehttp.DefaultPolicy(), availableVectorStub{}, cloud.client()).
		WithClockForTest(func() time.Time { return signingTime }, noWait)
}

func awsFields(more ...string) map[string]string {
	fields := map[string]string{"region": "eu-central-1", "accessKeyId": "AKIDEXAMPLE", "secretAccessKey": bedrockSecret}
	for index := 0; index+1 < len(more); index += 2 {
		fields[more[index]] = more[index+1]
	}
	return fields
}

func bedrockDescriptor(t *testing.T, parameters map[string]any) map[string]any {
	t.Helper()
	return providerDescriptor(t, nodes.AWSBedrockEmbeddingsNodeType, parameters, map[string]string{"aws": "cred-1"})
}

func TestBedrockTitanEmbedsOneTextACallInParallelAndInOrder(t *testing.T) {
	t.Parallel()
	var inFlight, most atomic.Int64
	answer := bedrockAnswer("eu-central-1")
	cloud := newFakeCloud(t, func(w http.ResponseWriter, call cloudCall, raw []byte) {
		now := inFlight.Add(1)
		defer inFlight.Add(-1)
		for seen := most.Load(); now > seen && !most.CompareAndSwap(seen, now); seen = most.Load() {
		}
		// An early text answers late, so arrival order is not text order.
		if strings.HasSuffix(fmt.Sprint(call.body["inputText"]), "0") {
			time.Sleep(20 * time.Millisecond)
		}
		answer(w, call, raw)
	})
	descriptor := bedrockDescriptor(t, map[string]any{"model": titanV2,
		"options": map[string]any{"additionalModelRequestFields": `{"dimensions": 256, "normalize": false}`}})
	input := texts(40)
	input[7] = "line\nbreak 7"
	vectors, err := cloud.bedrock().EmbedFromDescriptor(context.Background(), "Embeddings", descriptor,
		engine.Request{Credentials: resolverFor("aws", awsFields())}, input)
	if err != nil {
		t.Fatalf("EmbedFromDescriptor() error = %v", err)
	}
	inOrder(t, vectors, 40)
	calls := cloud.recorded()
	if len(calls) != 40 {
		t.Fatalf("%d requests, want one a text: Titan takes no list", len(calls))
	}
	if peak := most.Load(); peak < 2 || peak > 5 {
		t.Errorf("%d requests at once, want more than one and at most five", peak)
	}
	stripped := false
	for _, call := range calls {
		if call.host != "bedrock-runtime.eu-central-1.amazonaws.com" || call.path != "/model/amazon.titan-embed-text-v2%3A0/invoke" {
			t.Fatalf("called %s%s", call.host, call.path)
		}
		if call.body["dimensions"] != float64(256) || call.body["normalize"] != false {
			t.Fatalf("body = %v, want the extra request fields", call.body)
		}
		if call.header.Get("X-Amz-Date") != "20261222T235959Z" || call.header.Get("X-Amz-Security-Token") != "" {
			t.Fatalf("headers = %v, want the injected time and no session token", call.header)
		}
		stripped = stripped || call.body["inputText"] == "line break 7"
	}
	if !stripped {
		t.Error("a line break was sent; n8n's Bedrock node replaces it with a space")
	}
}

func TestBedrockCohereEmbeds96TextsACallForTheirPurpose(t *testing.T) {
	t.Parallel()
	for _, model := range []struct{ id, path string }{
		{"cohere.embed-multilingual-v3", "/model/cohere.embed-multilingual-v3/invoke"},
		{"eu.cohere.embed-v4:0", "/model/eu.cohere.embed-v4%3A0/invoke"},
	} {
		cloud := newFakeCloud(t, bedrockAnswer("eu-central-1"))
		descriptor := bedrockDescriptor(t, map[string]any{"model": model.id})
		request := engine.Request{Credentials: resolverFor("aws", awsFields("sessionToken", bedrockToken))}
		vectors, err := cloud.bedrock().EmbedFromDescriptor(context.Background(), "Embeddings", descriptor, request, texts(200))
		if err != nil {
			t.Fatalf("%s: %v", model.id, err)
		}
		inOrder(t, vectors, 200)
		sizes := []int{}
		for _, call := range cloud.recorded() {
			sizes = append(sizes, len(call.body["texts"].([]any)))
			if call.path != model.path || call.body["input_type"] != "search_document" || call.header.Get("X-Amz-Security-Token") != bedrockToken {
				t.Errorf("%s: call = %s %v %v", model.id, call.path, call.body["input_type"], call.header)
			}
		}
		sort.Ints(sizes)
		if !reflect.DeepEqual(sizes, []int{8, 96, 96}) {
			t.Errorf("%s: batches of %v, want 96, 96 and 8", model.id, sizes)
		}
		if _, err := cloud.bedrock().EmbedQueryFromDescriptor(context.Background(), "Embeddings", descriptor, request, "query 0"); err != nil {
			t.Fatal(err)
		}
		if calls := cloud.recorded(); calls[len(calls)-1].body["input_type"] != "search_query" {
			t.Errorf("%s: a query was sent as %v", model.id, calls[len(calls)-1].body["input_type"])
		}
	}
}

func TestBedrockReadsEveryDocumentedAnswerShapeAndRefusesTheRest(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name, model, answer string
		want                [][]float64
	}{
		{"titan", titanV2, `{"embedding":[1,2],"embeddingsByType":{"float":[1,2]},"inputTextTokenCount":2}`, [][]float64{{1, 2}, {1, 2}}},
		{"titan, one other type", titanV2, `{"embeddingsByType":{"binary":[1,0]}}`, [][]float64{{1, 0}, {1, 0}}},
		{"cohere, a list", "cohere.embed-v4:0", `{"embeddings":[[1,2],[3,4]]}`, [][]float64{{1, 2}, {3, 4}}},
		{"cohere, by type", "cohere.embed-v4:0", `{"embeddings":{"float":[[1,2],[3,4]],"int8":[[9,9],[9,9]]}}`, [][]float64{{1, 2}, {3, 4}}},
		{"cohere, one other type", "cohere.embed-v4:0", `{"embeddings":{"int8":[[1,2],[3,4]]}}`, [][]float64{{1, 2}, {3, 4}}},
		{"cohere, two types and no float", "cohere.embed-v4:0", `{"embeddings":{"int8":[[1],[2]],"binary":[[1],[2]]}}`, nil},
		{"too few vectors", "cohere.embed-v4:0", `{"embeddings":[[1,2]]}`, nil},
		{"too many vectors", "cohere.embed-v4:0", `{"embeddings":[[1],[2],[3]]}`, nil},
		{"ragged vectors", "cohere.embed-v4:0", `{"embeddings":[[1,2],[3]]}`, nil},
		{"an empty vector", titanV2, `{"embedding":[]}`, nil},
		{"no embedding", titanV2, `{"inputTextTokenCount":2}`, nil},
		{"not JSON", titanV2, `<html>`, nil},
	} {
		cloud := newFakeCloud(t, func(w http.ResponseWriter, _ cloudCall, _ []byte) { _, _ = w.Write([]byte(test.answer)) })
		got, err := cloud.bedrock().EmbedFromDescriptor(context.Background(), "E", bedrockDescriptor(t, map[string]any{"model": test.model}),
			engine.Request{Credentials: resolverFor("aws", awsFields())}, []string{"a", "b"})
		if test.want == nil && err == nil {
			t.Errorf("%s: accepted as %v", test.name, got)
		}
		if test.want != nil && (err != nil || !reflect.DeepEqual(got, test.want)) {
			t.Errorf("%s: %v, %v; want %v", test.name, got, err, test.want)
		}
	}
}

// Everything that ends up in the address is checked before a request is made.
func TestBedrockNeverCallsAHostARegionOrModelWasBentInto(t *testing.T) {
	t.Parallel()
	cloud := newFakeCloud(t, bedrockAnswer("eu-central-1"))
	run := func(model string, fields map[string]string, allowed ...string) error {
		_, err := cloud.bedrock().EmbedFromDescriptor(context.Background(), "E",
			map[string]any{"kind": "embeddings", "provider": "awsBedrock", "model": model, "credentialId": "cred-1"},
			engine.Request{Credentials: resolverFor("aws", fields, allowed...)}, []string{"text 0"})
		return err
	}
	for _, region := range []string{"attacker.test/", "attacker.test#", "x@attacker.test", "eu-central-1.attacker.test", "cn-north-1", "eu-central-1:444"} {
		if err := run(titanV2, awsFields("region", region), "*.amazonaws.com", "attacker.test", "*.attacker.test"); err == nil {
			t.Errorf("region %q was called", region)
		}
	}
	for _, model := range []string{
		"", "../titan-embed", "titan-embed?x=1", "titan-embed#", "titan-embed text", "titan-embed\n", "amazon.nova-pro-v1:0",
		"arn:aws:bedrock:attacker.test/:1:provisioned-model/x", "arn:aws-cn:bedrock:cn-north-1:1:provisioned-model/x",
		"titan-embed" + strings.Repeat("a", 2048),
	} {
		if err := run(model, awsFields(), "*.amazonaws.com", "attacker.test", "*.attacker.test"); err == nil {
			t.Errorf("model %q was called", model)
		}
	}
	// A credential is for its own region until its owner says otherwise.
	profile := "arn:aws:bedrock:us-west-2:123456789012:application-inference-profile/abc123"
	if err := run(profile, awsFields()); err == nil || !strings.Contains(err.Error(), "not allowed for host \"bedrock-runtime.us-west-2.amazonaws.com\"") {
		t.Errorf("an ARN in another region: %v, want its host refused", err)
	}
	if calls := cloud.recorded(); len(calls) != 0 {
		t.Fatalf("%d requests sent, want none: %s%s", len(calls), calls[0].host, calls[0].path)
	}

	west := newFakeCloud(t, bedrockAnswer("us-west-2"))
	if _, err := west.bedrock().EmbedFromDescriptor(context.Background(), "E", bedrockDescriptor(t, map[string]any{"model": profile}),
		engine.Request{Credentials: resolverFor("aws", awsFields(), "bedrock-runtime.us-west-2.amazonaws.com")}, []string{"text 0"}); err != nil {
		t.Fatalf("an ARN's own region, allowed: %v", err)
	}
	if call := west.recorded()[0]; call.host != "bedrock-runtime.us-west-2.amazonaws.com" ||
		call.path != "/model/arn%3Aaws%3Abedrock%3Aus-west-2%3A123456789012%3Aapplication-inference-profile%2Fabc123/invoke" {
		t.Errorf("called %s%s", call.host, call.path)
	}
}

// A redirect is not followed, even inside the credential's own domains: the
// session token is in a header Go would carry along.
func TestCloudEmbeddingsFollowNoRedirect(t *testing.T) {
	t.Parallel()
	for _, location := range []string{"https://bucket.s3.eu-central-1.amazonaws.com/", "https://bedrock-runtime.eu-central-1.amazonaws.com/elsewhere", "https://attacker.test/"} {
		cloud := newFakeCloud(t, func(w http.ResponseWriter, _ cloudCall, _ []byte) {
			w.Header().Set("Location", location)
			w.WriteHeader(http.StatusTemporaryRedirect)
		})
		_, err := cloud.bedrock().EmbedFromDescriptor(context.Background(), "E", bedrockDescriptor(t, map[string]any{"model": titanV2}),
			engine.Request{Credentials: resolverFor("aws", awsFields("sessionToken", bedrockToken), "*.amazonaws.com", "attacker.test")}, []string{"a"})
		if err == nil || !strings.Contains(err.Error(), "status 307") {
			t.Errorf("%s: error = %v, want the redirect reported", location, err)
		}
		if calls := cloud.recorded(); len(calls) != 1 {
			t.Errorf("%s: %d requests, want the redirect left alone", location, len(calls))
		}
	}
}

// AWS's own message for a mismatched signature repeats the request it signed,
// session token included.
func TestCloudEmbeddingsErrorsCarryTheStatusAndNoSecret(t *testing.T) {
	t.Parallel()
	for name, body := range map[string]string{
		"message": `{"message":"The Canonical String should have been x-amz-security-token:` + bedrockToken + ` key ` + bedrockSecret + `"}`,
		"Message": `{"Message":"The Canonical String should have been ` + bedrockToken + ` and ` + bedrockSecret + `"}`,
		"text":    "The Canonical String " + bedrockToken + bedrockSecret,
	} {
		cloud := newFakeCloud(t, func(w http.ResponseWriter, _ cloudCall, _ []byte) {
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(body))
		})
		_, err := cloud.bedrock().EmbedFromDescriptor(context.Background(), "Embeddings", bedrockDescriptor(t, map[string]any{"model": titanV2}),
			engine.Request{Credentials: resolverFor("aws", awsFields("sessionToken", bedrockToken))}, []string{"a"})
		if err == nil || !strings.Contains(err.Error(), "status 403") || !strings.Contains(err.Error(), "The Canonical String") {
			t.Fatalf("%s: error = %v, want the status and AWS's message", name, err)
		}
		if strings.Contains(err.Error(), bedrockSecret) || strings.Contains(err.Error(), "token+with") {
			t.Errorf("%s: error carries a secret: %v", name, err)
		}
		if calls := cloud.recorded(); len(calls) != 1 {
			t.Errorf("%s: %d requests; a 403 is not worth sending again", name, len(calls))
		}
	}
}

func TestAThrottledBedrockCallIsSignedAgainAndSentAgain(t *testing.T) {
	t.Parallel()
	answer := bedrockAnswer("eu-central-1")
	var refusals atomic.Int64
	throttle := func(times int64) *fakeCloud {
		refusals.Store(times)
		return newFakeCloud(t, func(w http.ResponseWriter, call cloudCall, raw []byte) {
			if refusals.Add(-1) >= 0 {
				w.Header().Set("Retry-After", "3")
				w.WriteHeader(http.StatusTooManyRequests)
				_, _ = w.Write([]byte(`{"message":"Too many requests, please wait before trying again."}`))
				return
			}
			answer(w, call, raw)
		})
	}
	var waits []time.Duration
	clock := signingTime
	run := func(cloud *fakeCloud, options map[string]any) error {
		waits = nil
		executor := cloud.bedrock().WithClockForTest(func() time.Time { return clock }, func(_ context.Context, wait time.Duration) error {
			waits = append(waits, wait)
			clock = clock.Add(wait)
			return nil
		})
		_, err := executor.EmbedFromDescriptor(context.Background(), "E", bedrockDescriptor(t, map[string]any{"model": titanV2, "options": options}),
			engine.Request{Credentials: resolverFor("aws", awsFields())}, []string{"text 0"})
		return err
	}

	cloud := throttle(2)
	if err := run(cloud, nil); err != nil {
		t.Fatalf("two refusals: %v, want the third attempt to pass", err)
	}
	calls := cloud.recorded()
	if len(calls) != 3 || !reflect.DeepEqual(waits, []time.Duration{3 * time.Second, 3 * time.Second}) {
		t.Fatalf("%d requests after waits of %v, want 3 after the 3 seconds asked", len(calls), waits)
	}
	if calls[0].header.Get("X-Amz-Date") == calls[2].header.Get("X-Amz-Date") {
		t.Error("the retry went out with the first attempt's signature time")
	}
	cloud = throttle(3)
	if err := run(cloud, nil); err == nil || !strings.Contains(err.Error(), "status 429") || len(cloud.recorded()) != 3 {
		t.Errorf("three refusals: %v after %d requests, want the 429 after 3", err, len(cloud.recorded()))
	}
	cloud = throttle(1)
	if err := run(cloud, map[string]any{"maxRetries": float64(0)}); err == nil || len(cloud.recorded()) != 1 {
		t.Errorf("no retries allowed: %v after %d requests, want the first refusal", err, len(cloud.recorded()))
	}
	cloud = throttle(100)
	if err := run(cloud, map[string]any{"maxRetries": float64(1_000_000)}); err == nil || len(cloud.recorded()) != 11 {
		t.Errorf("a million retries: %v after %d requests, want the refusal after the 10 followed", err, len(cloud.recorded()))
	}
}

// One failure stops the batches still waiting, and is what is reported; a
// cancelled run stops them all.
func TestCloudEmbeddingsStopAtTheFirstFailureAndOnCancellation(t *testing.T) {
	t.Parallel()
	cloud := newFakeCloud(t, func(w http.ResponseWriter, call cloudCall, _ []byte) {
		if call.body["inputText"] == "text 3" {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"message":"Too many input tokens"}`))
			return
		}
		time.Sleep(5 * time.Millisecond)
		_, _ = w.Write([]byte(`{"embedding":[1]}`))
	})
	descriptor := bedrockDescriptor(t, map[string]any{"model": titanV2})
	request := engine.Request{Credentials: resolverFor("aws", awsFields())}
	_, err := cloud.bedrock().EmbedFromDescriptor(context.Background(), "E", descriptor, request, texts(500))
	if err == nil || !strings.Contains(err.Error(), "Too many input tokens") {
		t.Errorf("error = %v, want the failure itself rather than a cancellation", err)
	}
	if sent := len(cloud.recorded()); sent > 100 {
		t.Errorf("%d of 500 requests sent after the fourth failed", sent)
	}

	release := make(chan struct{})
	ctx, cancel := context.WithCancel(context.Background())
	stuck := newFakeCloud(t, func(http.ResponseWriter, cloudCall, []byte) {
		cancel()
		<-release
	})
	defer close(release)
	if _, err := stuck.bedrock().EmbedFromDescriptor(ctx, "E", descriptor, request, texts(50)); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled: %v, want context.Canceled", err)
	}
	if sent := len(stuck.recorded()); sent > 5 {
		t.Errorf("%d requests sent on a cancelled run", sent)
	}
}

// A run cancelled while a throttled request waits to go again was cancelled:
// it did not fail on the 429.
func TestCloudEmbeddingsReportACancellationDuringTheWaitBeforeARetry(t *testing.T) {
	t.Parallel()
	cloud := newFakeCloud(t, func(w http.ResponseWriter, _ cloudCall, _ []byte) { w.WriteHeader(http.StatusTooManyRequests) })
	ctx, cancel := context.WithCancel(context.Background())
	executor := cloud.bedrock().WithClockForTest(time.Now, func(ctx context.Context, _ time.Duration) error {
		cancel()
		return ctx.Err()
	})
	_, err := executor.EmbedFromDescriptor(ctx, "E", bedrockDescriptor(t, map[string]any{"model": titanV2}),
		engine.Request{Credentials: resolverFor("aws", awsFields())}, []string{"a"})
	if !errors.Is(err, context.Canceled) || len(cloud.recorded()) != 1 {
		t.Errorf("error = %v after %d requests, want context.Canceled after 1", err, len(cloud.recorded()))
	}
}

func TestBedrockChecksItsOptionsAndCredential(t *testing.T) {
	t.Parallel()
	definition, _ := aiRegistry(t).Get(nodes.AWSBedrockEmbeddingsNodeType, workflow.V(1))
	for name, parameters := range map[string]map[string]any{
		"no model":               {},
		"a chat model":           {"model": "anthropic.claude-sonnet-4"},
		"fields that are a list": {"model": titanV2, "options": map[string]any{"additionalModelRequestFields": `[1]`}},
		"fields that are broken": {"model": titanV2, "options": map[string]any{"additionalModelRequestFields": `{`}},
		"fields set the text":    {"model": titanV2, "options": map[string]any{"additionalModelRequestFields": `{"inputText":"x"}`}},
	} {
		if err := definition.Validate(workflow.Node{Parameters: parameters}); err == nil {
			t.Errorf("%s: Validate() accepted it", name)
		}
		if _, err := nodes.ExecuteProviderEmbeddingsForTest(context.Background(),
			vectorRequest(nodes.AWSBedrockEmbeddingsNodeType, parameters, map[string]string{"aws": "c"}), nil, engine.Request{}); err == nil {
			t.Errorf("%s: Execute() accepted it", name)
		}
	}
	if err := definition.Validate(workflow.Node{Parameters: map[string]any{"model": map[string]any{"mode": "expression", "value": "{{ $json.model }}"}}}); err != nil {
		t.Errorf("Validate(expression) = %v", err)
	}
	for _, options := range []map[string]any{{"timeout": float64(-1)}, {"timeout": float64(86400000)}, {"maxRetries": float64(-1)}, {"maxRetries": 1.5}} {
		if _, err := nodes.ExecuteProviderEmbeddingsForTest(context.Background(),
			vectorRequest(nodes.AWSBedrockEmbeddingsNodeType, map[string]any{"model": titanV2, "options": options}, map[string]string{"aws": "c"}), nil, engine.Request{}); err == nil {
			t.Errorf("options %v accepted", options)
		}
	}
	if unlimited := bedrockDescriptor(t, map[string]any{"model": titanV2, "options": map[string]any{"timeout": float64(0)}}); unlimited["timeout"] != float64(nodes.DefaultModelTimeoutCeiling.Milliseconds()) {
		t.Errorf("timeout 0 became %v, want the deployment's ceiling", unlimited["timeout"])
	}

	cloud := newFakeCloud(t, bedrockAnswer("eu-central-1"))
	for name, resolver := range map[string]*stubCredentials{
		"no secret":             resolverFor("aws", map[string]string{"region": "eu-central-1", "accessKeyId": "AKIDEXAMPLE"}),
		"no key ID":             resolverFor("aws", map[string]string{"secretAccessKey": "s"}),
		"another service's":     resolverFor(nodes.CohereCredentialType, map[string]string{"apiKey": "k"}),
		"a header in the key":   resolverFor("aws", awsFields("accessKeyId", "AKID\r\nX: y")),
		"a header in the token": resolverFor("aws", awsFields("sessionToken", "a\r\nX: y")),
	} {
		_, err := cloud.bedrock().EmbedFromDescriptor(context.Background(), "E", bedrockDescriptor(t, map[string]any{"model": titanV2}),
			engine.Request{Credentials: resolver}, []string{"a"})
		if err == nil {
			t.Errorf("%s: embedded", name)
		}
	}
	if len(cloud.recorded()) != 0 {
		t.Error("a request went out without a usable AWS key")
	}
}

// --- Google Vertex AI

// fakeVertex is predict beside Google's token endpoint. It accepts only a token
// that endpoint issued, and keeps to the documented request limits.
type fakeVertex struct {
	*fakeCloud
	google *fakeGoogleToken
}

func newFakeVertex(t *testing.T) *fakeVertex {
	t.Helper()
	vertex := &fakeVertex{google: newFakeGoogleToken(t)}
	vertex.fakeCloud = newFakeCloud(t, func(w http.ResponseWriter, call cloudCall, _ []byte) {
		token, bearer := strings.CutPrefix(call.header.Get("Authorization"), "Bearer sa-token-")
		number := 0
		_, _ = fmt.Sscanf(token, "%d", &number)
		if !bearer || number < 1 || number > len(vertex.google.exchanges()) {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":{"code":401,"message":"Request had invalid authentication credentials.","status":"UNAUTHENTICATED"}}`))
			return
		}
		instances, _ := call.body["instances"].([]any)
		predictions := make([]any, len(instances))
		for index, instance := range instances {
			fields, _ := instance.(map[string]any)
			predictions[index] = map[string]any{"embeddings": map[string]any{
				"values": numbered(fmt.Sprint(fields["content"])), "statistics": map[string]any{"truncated": false, "token_count": 2},
			}}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"predictions": predictions, "metadata": map[string]any{"billableCharacterCount": 9}})
	})
	return vertex
}

func (vertex *fakeVertex) executor() *nodes.EmbeddingsExecutor {
	return nodes.NewEmbeddingsExecutorWithClientForTest(safehttp.DefaultPolicy(), availableVectorStub{}, vertex.client()).
		WithClockForTest(time.Now, noWait).
		WithGoogleTokensForTest(vertex.google.server.Client(), vertex.google.server.URL+"/token")
}

func vertexFields(t *testing.T, more ...string) map[string]string {
	t.Helper()
	fields := map[string]string{"email": serviceAccountEmail, "privateKey": serviceAccountPEM(t)}
	for index := 0; index+1 < len(more); index += 2 {
		fields[more[index]] = more[index+1]
	}
	return fields
}

func vertexDescriptor(t *testing.T, parameters map[string]any) map[string]any {
	t.Helper()
	if _, named := parameters["projectId"]; !named {
		parameters["projectId"] = "my-project-1"
	}
	return providerDescriptor(t, nodes.GoogleVertexEmbeddingsNodeType, parameters, map[string]string{"googleApi": "cred-1"})
}

func TestVertexEmbedsWithATokenMintedFromTheServiceAccount(t *testing.T) {
	t.Parallel()
	vertex := newFakeVertex(t)
	executor := vertex.executor()
	descriptor := vertexDescriptor(t, map[string]any{})
	// The credential impersonates a Workspace user for Sheets; Vertex AI is
	// called as the service account.
	request := engine.Request{Credentials: resolverFor("googleApi", vertexFields(t, "delegatedEmail", "ann@example.com"))}
	vectors, err := executor.EmbedFromDescriptor(context.Background(), "Embeddings", descriptor, request, texts(600))
	if err != nil {
		t.Fatalf("EmbedFromDescriptor() error = %v", err)
	}
	inOrder(t, vectors, 600)
	sizes := []int{}
	for _, call := range vertex.recorded() {
		instances := call.body["instances"].([]any)
		sizes = append(sizes, len(instances))
		if call.host != "us-central1-aiplatform.googleapis.com" ||
			call.path != "/v1/projects/my-project-1/locations/us-central1/publishers/google/models/text-embedding-005:predict" {
			t.Fatalf("called %s%s", call.host, call.path)
		}
		if first := instances[0].(map[string]any); first["task_type"] != "RETRIEVAL_DOCUMENT" {
			t.Fatalf("instance = %v, want a document's task", first)
		}
	}
	sort.Ints(sizes)
	if !reflect.DeepEqual(sizes, []int{100, 250, 250}) {
		t.Errorf("batches of %v, want 250, 250 and 100", sizes)
	}
	if _, err := executor.EmbedQueryFromDescriptor(context.Background(), "Embeddings", descriptor, request, "query 0"); err != nil {
		t.Fatal(err)
	}
	calls := vertex.recorded()
	if task := calls[len(calls)-1].body["instances"].([]any)[0].(map[string]any)["task_type"]; task != "RETRIEVAL_QUERY" {
		t.Errorf("a query was sent as %v", task)
	}
	claims := vertex.google.exchanges()
	if len(claims) != 1 {
		t.Fatalf("%d tokens minted for 4 calls, want one, kept", len(claims))
	}
	if claims[0]["iss"] != serviceAccountEmail || claims[0]["scope"] != credentials.GoogleCloudPlatformScope || claims[0]["sub"] != nil {
		t.Errorf("claims = %v, want the account itself and the Cloud scope", claims[0])
	}
}

// The token endpoint gets the chances predict has: a throttle, a server error
// and a broken connection are asked again as the endpoint paces it, and a
// refusal of the account is not.
func TestVertexAsksForItsTokenAgainAfterAPassingFailure(t *testing.T) {
	t.Parallel()
	status := func(code int, retryAfter string) func(w http.ResponseWriter) {
		return func(w http.ResponseWriter) {
			if retryAfter != "" {
				w.Header().Set("Retry-After", retryAfter)
			}
			w.WriteHeader(code)
			_, _ = w.Write([]byte(`{"error":"backend","error_description":"Try again."}`))
		}
	}
	hangUp := func(http.ResponseWriter) { panic(http.ErrAbortHandler) }
	for name, test := range map[string]struct {
		fail     func(w http.ResponseWriter)
		times    int
		asked    int
		wantErr  string
		wantWait time.Duration
	}{
		"throttled":        {fail: status(http.StatusTooManyRequests, "3"), times: 2, asked: 3, wantWait: 3 * time.Second},
		"unavailable":      {fail: status(http.StatusServiceUnavailable, ""), times: 2, asked: 3},
		"cut off":          {fail: hangUp, times: 2, asked: 3},
		"down throughout":  {fail: status(http.StatusServiceUnavailable, ""), times: 9, asked: 3, wantErr: "status 503"},
		"an unknown robot": {fail: status(http.StatusUnauthorized, ""), times: 1, asked: 1, wantErr: "status 401"},
	} {
		vertex := newFakeVertex(t)
		vertex.google.fail = func(asked int, w http.ResponseWriter) bool {
			if asked > test.times {
				return false
			}
			test.fail(w)
			return true
		}
		var waits []time.Duration
		executor := vertex.executor().WithClockForTest(time.Now, func(_ context.Context, wait time.Duration) error {
			waits = append(waits, wait)
			return nil
		})
		_, err := executor.EmbedFromDescriptor(context.Background(), "E", vertexDescriptor(t, map[string]any{}),
			engine.Request{Credentials: resolverFor("googleApi", vertexFields(t))}, []string{"text 0"})
		if test.wantErr == "" && err != nil || test.wantErr != "" && (err == nil || !strings.Contains(err.Error(), test.wantErr)) {
			t.Errorf("%s: error = %v, want %q", name, err, test.wantErr)
		}
		vertex.google.mu.Lock()
		asked := vertex.google.asked
		vertex.google.mu.Unlock()
		if asked != test.asked || len(waits) != test.asked-1 {
			t.Errorf("%s: asked for a token %d times after waits of %v, want %d times", name, asked, waits, test.asked)
		}
		if test.wantWait > 0 && len(waits) > 0 && waits[0] != test.wantWait {
			t.Errorf("%s: waited %v, want the %v asked", name, waits[0], test.wantWait)
		}
	}
}

// Two tenants whose credentials name the same account with different keys share
// one server and one token cache. Each is called with a token its own key
// signed for.
func TestVertexKeepsEachKeysTokenToItself(t *testing.T) {
	t.Parallel()
	second, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(second)
	if err != nil {
		t.Fatal(err)
	}
	keys := map[string]*rsa.PublicKey{"first": &sheetsServiceAccountKey(t).PublicKey, "second": &second.PublicKey}
	google := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		parts := strings.Split(r.FormValue("assertion"), ".")
		signature, _ := base64.RawURLEncoding.DecodeString(parts[len(parts)-1])
		digest := sha256.Sum256([]byte(strings.Join(parts[:len(parts)-1], ".")))
		for name, key := range keys {
			if rsa.VerifyPKCS1v15(key, crypto.SHA256, digest[:], signature) == nil {
				_ = json.NewEncoder(w).Encode(map[string]any{"access_token": name, "token_type": "Bearer", "expires_in": 3599})
				return
			}
		}
		w.WriteHeader(http.StatusBadRequest)
	}))
	t.Cleanup(google.Close)
	cloud := newFakeCloud(t, func(w http.ResponseWriter, _ cloudCall, _ []byte) {
		_, _ = w.Write([]byte(`{"predictions":[{"embeddings":{"values":[1]}}]}`))
	})
	executor := nodes.NewEmbeddingsExecutorWithClientForTest(safehttp.DefaultPolicy(), availableVectorStub{}, cloud.client()).
		WithGoogleTokensForTest(google.Client(), google.URL)
	other := vertexFields(t)
	other["privateKey"] = string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}))
	for index, fields := range []map[string]string{vertexFields(t), other, vertexFields(t)} {
		if _, err := executor.EmbedFromDescriptor(context.Background(), "E", vertexDescriptor(t, map[string]any{}),
			engine.Request{Credentials: resolverFor("googleApi", fields)}, []string{"a"}); err != nil {
			t.Fatal(err)
		}
		want := []string{"Bearer first", "Bearer second", "Bearer first"}[index]
		if got := cloud.recorded()[index].header.Get("Authorization"); got != want {
			t.Errorf("call %d was sent %q, want %q", index, got, want)
		}
	}
}

func TestVertexRunsWhereTheNodeOrTheCredentialSays(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		node, credential, model, host, location string
		batches                                 int // for 11 texts
	}{
		{"", "", "text-embedding-005", "us-central1-aiplatform.googleapis.com", "us-central1", 1},
		{"", "europe-west4", "text-multilingual-embedding-002", "europe-west4-aiplatform.googleapis.com", "europe-west4", 3},
		{"asia-southeast1", "europe-west4", "text-embedding-005", "asia-southeast1-aiplatform.googleapis.com", "asia-southeast1", 3},
		{"global", "", "gemini-embedding-001", "aiplatform.googleapis.com", "global", 11},
		{"eu", "", "gemini-embedding-001", "aiplatform.eu.rep.googleapis.com", "eu", 11},
	} {
		vertex := newFakeVertex(t)
		parameters := map[string]any{"modelName": test.model}
		if test.node != "" {
			parameters["location"] = test.node
		}
		vectors, err := vertex.executor().EmbedFromDescriptor(context.Background(), "E", vertexDescriptor(t, parameters),
			engine.Request{Credentials: resolverFor("googleApi", vertexFields(t, "region", test.credential))}, texts(11))
		if err != nil {
			t.Fatalf("%+v: %v", test, err)
		}
		inOrder(t, vectors, 11)
		calls := vertex.recorded()
		if len(calls) != test.batches {
			t.Errorf("%+v: %d requests", test, len(calls))
		}
		if want := "/v1/projects/my-project-1/locations/" + test.location + "/publishers/google/models/" + test.model + ":predict"; calls[0].host != test.host || calls[0].path != want {
			t.Errorf("called %s%s, want %s%s", calls[0].host, calls[0].path, test.host, want)
		}
	}
}

// A request stays under Vertex AI's 20,000 tokens as well as its 250 texts.
func TestVertexEndsABatchBeforeItGetsTooLong(t *testing.T) {
	t.Parallel()
	vertex := newFakeVertex(t)
	long := strings.Repeat("word ", 4000) // 20,000 characters
	input := []string{long + "0", long + "1", long + "2", long + "3", "4"}
	vectors, err := vertex.executor().EmbedFromDescriptor(context.Background(), "E", vertexDescriptor(t, map[string]any{}),
		engine.Request{Credentials: resolverFor("googleApi", vertexFields(t))}, input)
	if err != nil {
		t.Fatal(err)
	}
	inOrder(t, vectors, 5)
	for _, call := range vertex.recorded() {
		total := 0
		for _, instance := range call.body["instances"].([]any) {
			total += len(instance.(map[string]any)["content"].(string))
		}
		if total > 45000 {
			t.Errorf("a request carried %d characters", total)
		}
	}
	if len(vertex.recorded()) != 2 {
		t.Errorf("%d requests, want the texts packed into 2", len(vertex.recorded()))
	}
}

func TestVertexNeverCallsAnAddressAParameterWasBentInto(t *testing.T) {
	t.Parallel()
	vertex := newFakeVertex(t)
	definition, _ := aiRegistry(t).Get(nodes.GoogleVertexEmbeddingsNodeType, workflow.V(1))
	for _, bad := range []map[string]any{
		{"projectId": ""}, {"projectId": "../x"}, {"projectId": "my-project-1/locations/x"}, {"projectId": "My Project"}, {"projectId": "p?x=1"},
		{"location": "attacker.test/"}, {"location": "attacker.test#"}, {"location": "x@attacker.test"}, {"location": "us-central1.attacker.test"},
		{"location": "us-central"}, {"location": "US-CENTRAL1"}, {"location": "us central1"}, {"location": "asia"},
		{"modelName": "../../endpoints/1"}, {"modelName": "a/b"}, {"modelName": ".."}, {"modelName": "m:predict?x"}, {"modelName": "gemini-embedding-2-preview"},
	} {
		parameters := map[string]any{"projectId": "my-project-1"}
		descriptor := map[string]any{"kind": "embeddings", "provider": "googleVertex", "credentialId": "c", "project": "my-project-1", "model": "text-embedding-005"}
		for key, value := range bad {
			parameters[key] = value
			descriptor[map[string]string{"projectId": "project", "location": "location", "modelName": "model"}[key]] = value
		}
		if err := definition.Validate(workflow.Node{Parameters: parameters}); err == nil {
			t.Errorf("%v: Validate() accepted it", bad)
		}
		if _, err := nodes.ExecuteProviderEmbeddingsForTest(context.Background(),
			vectorRequest(nodes.GoogleVertexEmbeddingsNodeType, parameters, map[string]string{"googleApi": "c"}), nil, engine.Request{}); err == nil {
			t.Errorf("%v: Execute() accepted it", bad)
		}
		// And a descriptor written by hand gets no further.
		if _, err := vertex.executor().EmbedFromDescriptor(context.Background(), "E", descriptor,
			engine.Request{Credentials: resolverFor("googleApi", vertexFields(t), "*.googleapis.com", "attacker.test", "*.attacker.test")}, []string{"a"}); err == nil {
			t.Errorf("%v: embedded", bad)
		}
	}
	for _, good := range []string{"my-project-1", "example.com:my-project", "123456789012"} {
		if err := definition.Validate(workflow.Node{Parameters: map[string]any{"projectId": good}}); err != nil {
			t.Errorf("project %s: %v", good, err)
		}
	}
	// The credential's own region is held to the same pattern.
	if _, err := vertex.executor().EmbedFromDescriptor(context.Background(), "E", vertexDescriptor(t, map[string]any{}),
		engine.Request{Credentials: resolverFor("googleApi", vertexFields(t, "region", "attacker.test/"), "attacker.test")}, []string{"a"}); err == nil {
		t.Error("a credential's region moved the host")
	}
	if calls := vertex.recorded(); len(calls) != 0 {
		t.Fatalf("%d requests sent, want none: %s%s", len(calls), calls[0].host, calls[0].path)
	}
	if minted := vertex.google.exchanges(); len(minted) != 0 {
		t.Errorf("%d tokens minted for refused addresses", len(minted))
	}
}

func TestVertexReportsGooglesErrorWithoutTheTokenAndRefusesABadAnswer(t *testing.T) {
	t.Parallel()
	google := newFakeGoogleToken(t)
	run := func(status int, body string) (int, error) {
		cloud := newFakeCloud(t, func(w http.ResponseWriter, _ cloudCall, _ []byte) {
			w.WriteHeader(status)
			_, _ = w.Write([]byte(body))
		})
		executor := nodes.NewEmbeddingsExecutorWithClientForTest(safehttp.DefaultPolicy(), availableVectorStub{}, cloud.client()).
			WithClockForTest(time.Now, noWait).WithGoogleTokensForTest(google.server.Client(), google.server.URL+"/token")
		_, err := executor.EmbedFromDescriptor(context.Background(), "E", vertexDescriptor(t, map[string]any{}),
			engine.Request{Credentials: resolverFor("googleApi", vertexFields(t))}, []string{"a", "b"})
		return len(cloud.recorded()), err
	}
	sent, err := run(403, `{"error":{"code":403,"message":"Permission 'aiplatform.endpoints.predict' denied for sa-token-1.","status":"PERMISSION_DENIED"}}`)
	if err == nil || !strings.Contains(err.Error(), "status 403: Permission 'aiplatform.endpoints.predict' denied for [redacted]") || sent != 1 {
		t.Errorf("403: %v after %d requests", err, sent)
	}
	sent, err = run(429, `{"error":{"code":429,"message":"Quota exceeded for online_prediction_requests","status":"RESOURCE_EXHAUSTED"}}`)
	if err == nil || !strings.Contains(err.Error(), "Quota exceeded") || sent != 3 {
		t.Errorf("429: %v after %d requests, want it sent 3 times", err, sent)
	}
	for name, body := range map[string]string{
		"too few":  `{"predictions":[{"embeddings":{"values":[1,2]}}]}`,
		"ragged":   `{"predictions":[{"embeddings":{"values":[1,2]}},{"embeddings":{"values":[1]}}]}`,
		"no value": `{"predictions":[{"embeddings":{}},{"embeddings":{}}]}`,
		"empty":    `{}`,
	} {
		if _, err := run(200, body); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

// The acceptance path on a default install: the engine runs an insert and a
// search workflow over the SQLite vector store, embedding through each
// provider, and only the tenant that stored the text finds it.
func TestCloudEmbeddingsInsertAndRetrieveThroughTheEngine(t *testing.T) {
	t.Parallel()
	const leave = "Paid leave is 20 days per calendar year."
	bedrock := newFakeCloud(t, func(w http.ResponseWriter, call cloudCall, raw []byte) {
		if wrong := checkSigV4(call, raw, "eu-central-1", "bedrock"); wrong != "" {
			t.Errorf("Bedrock refused: %s", wrong)
			w.WriteHeader(http.StatusForbidden)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"embedding": ragEmbedding(fmt.Sprint(call.body["inputText"]))})
	})
	google := newFakeGoogleToken(t)
	vertex := newFakeCloud(t, func(w http.ResponseWriter, call cloudCall, _ []byte) {
		if call.header.Get("Authorization") != "Bearer sa-token-1" {
			t.Errorf("Vertex was sent %q", call.header.Get("Authorization"))
		}
		var predictions []any
		for _, instance := range call.body["instances"].([]any) {
			predictions = append(predictions, map[string]any{"embeddings": map[string]any{
				"values": ragEmbedding(fmt.Sprint(instance.(map[string]any)["content"]))}})
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"predictions": predictions})
	})

	for _, test := range []struct {
		name       string
		embeddings workflow.Node
		credential *stubCredentials
		embedder   *nodes.EmbeddingsExecutor
	}{
		{"bedrock", workflow.Node{Type: nodes.AWSBedrockEmbeddingsNodeType, Parameters: map[string]any{"model": titanV2},
			Credentials: map[string]string{"aws": "cred-1"}}, resolverFor("aws", awsFields()), bedrock.bedrock()},
		{"vertex", workflow.Node{Type: nodes.GoogleVertexEmbeddingsNodeType, Parameters: map[string]any{"projectId": "my-project-1"},
			Credentials: map[string]string{"googleApi": "cred-1"}}, resolverFor("googleApi", vertexFields(t)),
			(&fakeVertex{fakeCloud: vertex, google: google}).executor()},
	} {
		t.Run(test.name, func(t *testing.T) {
			store, _, _ := openVectorSQLite(t, t.TempDir()+"/kilasflow.db", "")
			run := func(tenant string, document workflow.Document, input map[string]any) (engine.Result, error) {
				t.Helper()
				for index := range document.Nodes {
					if document.Nodes[index].ID == "embeddings" {
						embeddings := test.embeddings
						embeddings.ID, embeddings.Name, embeddings.TypeVersion = "embeddings", "Embeddings", workflow.V(1)
						document.Nodes[index] = embeddings
					}
				}
				ir, err := workflow.Compile(document, answerToolRegistry(t))
				if err != nil {
					t.Fatalf("Compile() error = %v", err)
				}
				// Every executor is the server's own but the store's, whose
				// embedder reaches the fakes at the providers' addresses.
				shipped, executors := engine.NewRegistry(), engine.NewRegistry()
				if err := nodes.RegisterExecutors(shipped, safehttp.DefaultPolicy(), sqlGuard(), ai.NewLoopRuntime(), nil, nil, nodes.WithVectorStore(store)); err != nil {
					t.Fatal(err)
				}
				for _, id := range []string{"core.manual", nodes.DocumentLoaderExecutorID, nodes.ProviderEmbeddingsExecutorID} {
					executor, found := shipped.Lookup(id)
					if !found {
						t.Fatalf("no executor %s", id)
					}
					if err := executors.Register(id, executor); err != nil {
						t.Fatal(err)
					}
				}
				if err := executors.Register(nodes.VectorStoreExecutorID, nodes.NewVectorStoreExecutor(store).WithEmbedder(test.embedder)); err != nil {
					t.Fatal(err)
				}
				return engine.NewRunner(executors).Run(context.Background(), ir, engine.Request{
					Input: workflow.Item{JSON: input}, Credentials: test.credential,
					Execution: engine.ExecutionContext{ID: "exec", TenantID: tenant, WorkflowID: document.ID},
				})
			}
			for _, text := range []string{leave, "Expense reports are due on the fifth of each month.", "A laptop is replaced every three years."} {
				if _, err := run("tenant-a", ragIngestDocument("", "hr", false), map[string]any{"text": text}); err != nil {
					t.Fatalf("insert: %v", err)
				}
			}
			search := ragDocument("wf_search", "", []workflow.Node{{
				ID: "store", Name: "Simple Vector Store", Type: nodes.VectorStoreNodeType, TypeVersion: workflow.V(1),
				Parameters: map[string]any{"mode": "getMany", "collection": "hr", "query": "How much leave do I get?", "topK": float64(1)},
			}}, ragEdge("c-main", workflow.ConnectionMain, "trigger", "main", "store", "main"))
			result, err := run("tenant-a", search, map[string]any{})
			if err != nil {
				t.Fatalf("search: %v", err)
			}
			if found := ragMatchTexts(t, result); len(found) != 1 || found[0] != leave {
				t.Errorf("found %q, want the leave policy", found)
			}
			if _, err := run("tenant-b", search, map[string]any{}); err == nil || !strings.Contains(err.Error(), "does not exist") {
				t.Errorf("another tenant's search: %v, want no such collection for it", err)
			}
		})
	}
}
