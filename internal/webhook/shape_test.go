package webhook_test

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha512"
	"encoding/hex"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/webhook"
)

func delivery(t *testing.T, body, contentType string, binding repository.WebhookBinding) webhook.Delivery {
	t.Helper()
	request := httptest.NewRequest(http.MethodPost, "/webhook/abc", strings.NewReader(body))
	if contentType != "" {
		request.Header.Set("Content-Type", contentType)
	}
	handler := webhook.NewHandler(nil, nil, nil, nil, webhook.DefaultLimits())
	built, err := webhook.ReadDeliveryForTest(handler, request, binding)
	if err != nil {
		t.Fatalf("readDelivery() error = %v", err)
	}
	return built
}

// TestShapesProduceTheItemEachTriggerFamilyExpects is the point of the ticket.
//
// One hardcoded envelope meant no imported trigger saw the shape it expected:
// an n8n workflow reads $json.body, and a WAHA workflow reads $json.event —
// which was undefined, because the event was at $json.body.event.
func TestShapesProduceTheItemEachTriggerFamilyExpects(t *testing.T) {
	t.Parallel()

	binding := repository.WebhookBinding{Path: "waha-webhook", Method: http.MethodPost}
	built := delivery(t, `{"event":"message","session":"default"}`, "application/json", binding)

	t.Run("envelope keeps today's keys", func(t *testing.T) {
		item := webhook.ShapeEnvelope.Apply(built)
		for _, key := range []string{"method", "path", "headers", "query", "body"} {
			if _, present := item[key]; !present {
				t.Errorf("envelope is missing %q; an already-activated workflow would change behaviour", key)
			}
		}
		// The label the author configured, not the opaque route the URL carries.
		if item["path"] != "waha-webhook" {
			t.Errorf("path = %#v, want the author's label", item["path"])
		}
	})

	t.Run("n8nCore matches n8n's own webhook node", func(t *testing.T) {
		item := webhook.ShapeN8NCore.Apply(built)
		for _, key := range []string{"body", "headers", "params", "query", "webhookUrl", "executionMode"} {
			if _, present := item[key]; !present {
				t.Errorf("n8nCore is missing %q", key)
			}
		}
		if _, unwanted := item["method"]; unwanted {
			t.Error("n8nCore carries method, which n8n's node does not emit")
		}
		// params is present and empty rather than absent: this binding has no
		// route pattern behind it, so there are no path parameters to extract,
		// and an expression reading it should get an empty object.
		params, ok := item["params"].(map[string]any)
		if !ok || len(params) != 0 {
			t.Errorf("params = %#v, want an empty object", item["params"])
		}
		if item["executionMode"] != "production" {
			t.Errorf("executionMode = %#v, want production", item["executionMode"])
		}
	})

	t.Run("jwtPayload distinguishes a verified token from none", func(t *testing.T) {
		// No token was verified: the key is absent, so a workflow branching on
		// `$json.jwtPayload` reads a caller that presented nothing.
		anonymous := webhook.ShapeN8NCore.Apply(built)
		if _, present := anonymous["jwtPayload"]; present {
			t.Error("n8nCore carries jwtPayload for a delivery with no verified token")
		}

		// A token that verified but carried no claims is still a verified
		// caller, and n8n sets the field whenever verification returned an
		// object — so the empty payload must be visible as one, not as an
		// unauthenticated delivery.
		empty := built
		empty.Claims = map[string]any{}
		item := webhook.ShapeN8NCore.Apply(empty)
		claims, present := item["jwtPayload"].(map[string]any)
		if !present {
			t.Fatalf("jwtPayload = %#v, want the empty payload present", item["jwtPayload"])
		}
		if len(claims) != 0 {
			t.Errorf("jwtPayload = %#v, want the verified empty payload", claims)
		}

		signed := built
		signed.Claims = map[string]any{"sub": "ada"}
		if claims, _ := webhook.ShapeN8NCore.Apply(signed)["jwtPayload"].(map[string]any); claims["sub"] != "ada" {
			t.Errorf("jwtPayload = %#v, want the token's subject", claims)
		}
	})

	// A route pattern's variables become the item's parameters, which is how
	// n8n serves `/user/:id` and what KilasFlow answered 404 to.
	t.Run("path parameters come from the route pattern", func(t *testing.T) {
		parameterised := repository.WebhookBinding{Path: "user/:id/orders", Method: http.MethodGet}
		withParams := delivery(t, `{}`, "application/json", parameterised)
		withParams.Params = map[string]any{"id": "42"}
		item := webhook.ShapeN8NCore.Apply(withParams)
		params, _ := item["params"].(map[string]any)
		if params["id"] != "42" {
			t.Errorf("params = %#v, want the captured path parameter", item["params"])
		}
	})

	t.Run("bodyAsItem puts the event at the top level", func(t *testing.T) {
		item := webhook.ShapeBodyAsItem.Apply(built)
		if item["event"] != "message" {
			t.Errorf("$json.event = %#v, want it resolvable at the top level", item["event"])
		}
		if item["session"] != "default" {
			t.Errorf("$json.session = %#v, want the WAHA envelope readable directly", item["session"])
		}
		if _, nested := item["body"]; nested {
			t.Error("bodyAsItem nested the body under a key")
		}
	})
}

// TestANonJSONBodyReachesTheTriggerIntact covers form-encoded, plain text and
// binary bodies, which used to be decoded into nothing useful.
func TestANonJSONBodyReachesTheTriggerIntact(t *testing.T) {
	t.Parallel()

	for name, testCase := range map[string]struct {
		body        string
		contentType string
		check       func(*testing.T, any)
	}{
		"plain text": {
			body: "hello there", contentType: "text/plain",
			check: func(t *testing.T, body any) {
				if body != "hello there" {
					t.Errorf("body = %#v, want the text verbatim", body)
				}
			},
		},
		"form encoded": {
			body: "From=%2B628123&Body=basic+plan%3F", contentType: "application/x-www-form-urlencoded",
			check: func(t *testing.T, body any) {
				fields, ok := body.(map[string]any)
				if !ok {
					t.Fatalf("body = %#v, want a decoded object", body)
				}
				if fields["From"] != "+628123" || fields["Body"] != "basic plan?" {
					t.Errorf("body = %#v, want the form fields decoded", fields)
				}
			},
		},
	} {
		t.Run(name, func(t *testing.T) {
			built := delivery(t, testCase.body, testCase.contentType, repository.WebhookBinding{Path: "p"})
			testCase.check(t, built.Body)
			// The exact bytes survive whatever the content type.
			if string(built.RawBody) != testCase.body {
				t.Errorf("raw body = %q, want %q", built.RawBody, testCase.body)
			}
			item := webhook.ShapeEnvelope.Apply(built)
			if item["contentType"] != testCase.contentType {
				t.Errorf("contentType = %#v, want %q available to the workflow", item["contentType"], testCase.contentType)
			}
		})
	}
}

// TestHeadersReachTheItemLowerCasedAndUnredacted is the half of the header
// finding the boundary owns.
//
// Header names arrived in Go's canonical case, so an imported workflow's own
// `$json.headers['x-api-key']` check was always undefined, and credential-like
// values were replaced with "[redacted]" before the item was ever built — so a
// workflow could not read its own caller's key, cookie or content type. Host was
// missing altogether. Redaction still happens where it belongs: on the stored
// record and on every API read.
func TestHeadersReachTheItemLowerCasedAndUnredacted(t *testing.T) {
	t.Parallel()

	request := httptest.NewRequest(http.MethodPost, "/webhook/abc", strings.NewReader(`{}`))
	request.Header.Set("X-Api-Key", "abc")
	request.Header.Set("Authorization", "Bearer caller-secret")
	request.Host = "flows.example.test"
	handler := webhook.NewHandler(nil, nil, nil, nil, webhook.DefaultLimits())
	built, err := webhook.ReadDeliveryForTest(handler, request, repository.WebhookBinding{Path: "headers", Method: http.MethodPost})
	if err != nil {
		t.Fatalf("readDelivery() error = %v", err)
	}

	item := webhook.ShapeN8NCore.Apply(built)
	headers, ok := item["headers"].(map[string]any)
	if !ok {
		t.Fatalf("headers = %#v, want an object", item["headers"])
	}
	if headers["x-api-key"] != "abc" {
		t.Errorf("x-api-key = %#v, want the caller's real value under its lower-case name", headers["x-api-key"])
	}
	if headers["authorization"] != "Bearer caller-secret" {
		t.Errorf("authorization = %#v, want the value the workflow runs on", headers["authorization"])
	}
	if headers["host"] != "flows.example.test" {
		t.Errorf("host = %#v, want the address the request was addressed to", headers["host"])
	}
	if _, canonical := headers["X-Api-Key"]; canonical {
		t.Error("the canonical-case name is still present; an n8n workflow looks up the lower-case one")
	}
}

// TestEveryBodyTypeN8NAcceptsIsDecoded covers multipart, XML, repeated form
// keys and a body that is not text at all.
func TestEveryBodyTypeN8NAcceptsIsDecoded(t *testing.T) {
	t.Parallel()

	t.Run("multipart fields and files", func(t *testing.T) {
		var body bytes.Buffer
		writer := multipart.NewWriter(&body)
		_ = writer.WriteField("name", "alice")
		_ = writer.WriteField("tags", "a")
		_ = writer.WriteField("tags", "b")
		part, err := writer.CreateFormFile("upload", "note.txt")
		if err != nil {
			t.Fatalf("CreateFormFile() error = %v", err)
		}
		_, _ = part.Write([]byte("hello file"))
		_ = writer.Close()

		built := delivery(t, body.String(), writer.FormDataContentType(), repository.WebhookBinding{Path: "p"})
		fields, ok := built.Body.(map[string]any)
		if !ok {
			t.Fatalf("body = %#v, want an object rather than the raw multipart text", built.Body)
		}
		if fields["name"] != "alice" {
			t.Errorf("name = %#v, want the field", fields["name"])
		}
		tags, ok := fields["tags"].([]any)
		if !ok || len(tags) != 2 || tags[0] != "a" || tags[1] != "b" {
			t.Errorf("tags = %#v, want a repeated field as a list", fields["tags"])
		}
		file, ok := fields["upload"].(map[string]any)
		if !ok {
			t.Fatalf("upload = %#v, want the file part decoded", fields["upload"])
		}
		if file["fileName"] != "note.txt" || file["fileSize"] != float64(len("hello file")) {
			t.Errorf("upload = %#v, want the file's name and size", file)
		}
		if file["data"] != "aGVsbG8gZmlsZQ==" {
			t.Errorf("upload data = %#v, want the bytes base64-encoded", file["data"])
		}
	})

	t.Run("xml becomes an object", func(t *testing.T) {
		built := delivery(t, `<a><b>1</b></a>`, "application/xml", repository.WebhookBinding{Path: "p"})
		decoded, ok := built.Body.(map[string]any)
		if !ok {
			t.Fatalf("body = %#v, want an object rather than the raw XML", built.Body)
		}
		inner, ok := decoded["a"].(map[string]any)
		if !ok || inner["b"] != "1" {
			t.Fatalf("body = %#v, want {a: {b: \"1\"}}", decoded)
		}
	})

	t.Run("repeated form keys are lists", func(t *testing.T) {
		built := delivery(t, "tags[]=a&tags[]=b&y=2&y=3", "application/x-www-form-urlencoded", repository.WebhookBinding{Path: "p"})
		fields, ok := built.Body.(map[string]any)
		if !ok {
			t.Fatalf("body = %#v, want an object", built.Body)
		}
		y, ok := fields["y"].([]any)
		if !ok || len(y) != 2 || y[0] != "2" || y[1] != "3" {
			t.Errorf("y = %#v, want both values", fields["y"])
		}
	})

	t.Run("nothing of a body is left out", func(t *testing.T) {
		const form, xml = "application/x-www-form-urlencoded", "text/xml"
		object := func(pairs ...any) map[string]any {
			made := map[string]any{}
			for index := 0; index < len(pairs); index += 2 {
				made[pairs[index].(string)] = pairs[index+1]
			}
			return made
		}
		for name, test := range map[string]struct {
			body, contentType string
			want              any
		}{
			"a form with a semicolon":  {"note=beef;+no+salt&off=10%&qty=2", form, object("note", "beef; no salt", "off", "10%", "qty", "2")},
			"JSON sent as a form":      {`{"note":"a;b","off":"10%"}`, form, object("note", "a;b", "off", "10%")},
			"text sent as a form":      {"beef; no salt", form, "beef; no salt"},
			"XML in Latin-1":           {`<?xml version="1.0" encoding="ISO-8859-1"?><n>Jos` + "\xe9" + `</n>`, xml, object("n", "José")},
			"XML that only says it is": {`<?xml version="1.0" encoding="ISO-8859-1"?><n><id>7</id></n>`, xml, object("n", object("id", "7"))},
			"XML text around a child":  {`<p>Pay <b>7</b> now</p>`, xml, object("p", object("_", "Pay  now", "b", "7"))},
			"XML text before a child":  {`<p>Pay<b>7</b></p>`, xml, object("p", object("_", "Pay", "b", "7"))},
			"XML written over lines":   {"<p>\n  <b> 7 </b>\n</p>", xml, object("p", object("b", "7"))},
			"XML text by an attribute": {`<p id="1">Pay</p>`, xml, object("p", object("$", object("id", "1"), "_", "Pay"))},
		} {
			if built := delivery(t, test.body, test.contentType, repository.WebhookBinding{Path: "p"}); !reflect.DeepEqual(built.Body, test.want) {
				t.Errorf("%s: %#v, want %#v", name, built.Body, test.want)
			}
		}
		request := httptest.NewRequest(http.MethodGet, "/webhook/abc?q=beef;salt&off=10%&qty=2&qty=3", nil)
		if got, want := webhook.RequestQuery(request), object("q", "beef;salt", "off", "10%", "qty", []any{"2", "3"}); !reflect.DeepEqual(got, want) {
			t.Errorf("query = %#v, want %#v", got, want)
		}
	})

	t.Run("bytes that are not text keep their bytes", func(t *testing.T) {
		payload := string([]byte{0x89, 'P', 'N', 'G', 0x00, 0x01, 0xff})
		built := delivery(t, payload, "application/octet-stream", repository.WebhookBinding{Path: "p"})
		decoded, ok := built.Body.(map[string]any)
		if !ok {
			t.Fatalf("body = %#v, want the bytes carried rather than forced through a string", built.Body)
		}
		if decoded["fileSize"] != float64(len(payload)) {
			t.Errorf("fileSize = %#v, want %d", decoded["fileSize"], len(payload))
		}
		encoded, _ := decoded["data"].(string)
		if !strings.Contains(encoded, "iVBORw") {
			t.Errorf("data = %q, want the payload base64-encoded", encoded)
		}
	})
}

// TestHMACVerificationUsesTheExactBytes is what the raw-body capture exists for.
//
// WAHA signs a sha512 over the raw body. A body decoded and re-marshalled does
// not hash to the same value, so before the bytes were carried this check could
// not be written — only approximated, which is what n8n's own community trigger
// warns loudly about when it has to fall back to re-serialising.
func TestHMACVerificationUsesTheExactBytes(t *testing.T) {
	t.Parallel()

	const secret = "shared-signing-secret"
	// Deliberately formatted so that a re-marshal would not reproduce it:
	// different key order and incidental whitespace.
	const body = `{"session":"default",  "event":"message"}`

	mac := hmac.New(sha512.New, []byte(secret))
	mac.Write([]byte(body))
	signature := hex.EncodeToString(mac.Sum(nil))

	verify := webhook.HMACSchemeVerifier(webhook.HMACScheme{Header: "X-Webhook-Hmac", Algorithm: "sha512", Encoding: "hex"}, func(webhook.Delivery) (string, error) {
		return secret, nil
	})

	t.Run("a correct signature passes", func(t *testing.T) {
		request := httptest.NewRequest(http.MethodPost, "/webhook/abc", strings.NewReader(body))
		request.Header.Set("X-Webhook-Hmac", signature)
		handler := webhook.NewHandler(nil, nil, nil, nil, webhook.DefaultLimits())
		built, err := webhook.ReadDeliveryForTest(handler, request, repository.WebhookBinding{})
		if err != nil {
			t.Fatalf("readDelivery() error = %v", err)
		}
		if err := verify(built); err != nil {
			t.Errorf("verification failed on a correctly signed body: %v", err)
		}
		// The proof that re-marshalling would have broken it.
		remarshalled, _ := json.Marshal(built.Body)
		if string(remarshalled) == body {
			t.Skip("the fixture happens to round-trip; the assertion below is vacuous")
		}
		again := hmac.New(sha512.New, []byte(secret))
		again.Write(remarshalled)
		if hex.EncodeToString(again.Sum(nil)) == signature {
			t.Error("a re-marshalled body produced the same signature; the fixture does not exercise the difference")
		}
	})

	t.Run("a wrong signature is refused", func(t *testing.T) {
		request := httptest.NewRequest(http.MethodPost, "/webhook/abc", strings.NewReader(body))
		request.Header.Set("X-Webhook-Hmac", strings.Repeat("0", len(signature)))
		handler := webhook.NewHandler(nil, nil, nil, nil, webhook.DefaultLimits())
		built, _ := webhook.ReadDeliveryForTest(handler, request, repository.WebhookBinding{})
		if err := verify(built); err == nil {
			t.Error("a wrong signature was accepted")
		}
	})

	t.Run("a missing signature is refused", func(t *testing.T) {
		request := httptest.NewRequest(http.MethodPost, "/webhook/abc", strings.NewReader(body))
		handler := webhook.NewHandler(nil, nil, nil, nil, webhook.DefaultLimits())
		built, _ := webhook.ReadDeliveryForTest(handler, request, repository.WebhookBinding{})
		if err := verify(built); err == nil {
			t.Error("an absent signature was accepted; a verifier that does that verifies nothing")
		}
	})
}

// TestAnUnregisteredTriggerKeepsTheEnvelope covers every binding written before
// node types were recorded.
func TestAnUnregisteredTriggerKeepsTheEnvelope(t *testing.T) {
	t.Parallel()

	registry := webhook.NewRegistry()
	if kind := registry.Lookup("kilasflow.somethingNew"); kind.Shape != webhook.ShapeEnvelope {
		t.Errorf("unregistered trigger shape = %q, want the envelope", kind.Shape)
	}
	if kind := registry.Lookup(""); kind.Verify != nil {
		t.Error("an unregistered trigger must not verify anything")
	}
}

// An XML body nested past what the execution store can encode is kept as text,
// the way a JSON body that deep is. Decoded, 20,000 nested elements were an
// item json.Marshal refuses ("exceeded max depth"), so the delivery could not
// become a run.
func TestDeeplyNestedXMLBodyIsKeptAsText(t *testing.T) {
	t.Parallel()

	nested := func(depth int) string {
		return strings.Repeat("<a>", depth) + "x" + strings.Repeat("</a>", depth)
	}
	deep := delivery(t, nested(20_000), "application/xml", repository.WebhookBinding{Path: "p"})
	if text, ok := deep.Body.(string); !ok || text != nested(20_000) {
		t.Fatalf("body = %T, want the XML kept as text", deep.Body)
	}
	for _, shape := range []webhook.Shape{webhook.ShapeEnvelope, webhook.ShapeN8NCore, webhook.ShapeBodyAsItem} {
		if _, err := json.Marshal(shape.Apply(deep)); err != nil {
			t.Fatalf("%s item does not encode: %v", shape, err)
		}
	}

	// Within the bound an XML body is still an object.
	shallow := delivery(t, nested(1000), "application/xml", repository.WebhookBinding{Path: "p"})
	if _, ok := shallow.Body.(map[string]any); !ok {
		t.Fatalf("1000-deep body = %T, want an object", shallow.Body)
	}
	if _, err := json.Marshal(shallow.Body); err != nil {
		t.Fatalf("1000-deep body does not encode: %v", err)
	}
}

// A JSON body just under encoding/json's own 10,000-level limit is valid and
// decodes, but the envelope wraps it in two more levels, and the stored item
// could then never be read back. Past 1,000 levels it is kept as text, as a
// deep XML body is.
func TestDeeplyNestedJSONBodyIsKeptAsText(t *testing.T) {
	t.Parallel()

	nested := func(depth int) string {
		return strings.Repeat(`{"a":[`, depth/2) + `"x ] } [ {"` + strings.Repeat(`]}`, depth/2)
	}
	body := nested(10_000)
	if !json.Valid([]byte(body)) {
		t.Fatal("the test body must be valid JSON")
	}
	deep := delivery(t, body, "application/json", repository.WebhookBinding{Path: "p"})
	if text, ok := deep.Body.(string); !ok || text != body {
		t.Fatalf("body = %T, want the JSON kept as text", deep.Body)
	}
	for _, shape := range []webhook.Shape{webhook.ShapeEnvelope, webhook.ShapeN8NCore, webhook.ShapeBodyAsItem} {
		encoded, err := json.Marshal(shape.Apply(deep))
		if err != nil {
			t.Fatalf("%s item does not encode: %v", shape, err)
		}
		var decoded any
		if err := json.Unmarshal(encoded, &decoded); err != nil {
			t.Fatalf("%s item does not read back: %v", shape, err)
		}
	}

	// Within the bound a JSON body is still decoded, and brackets inside a
	// string are not counted toward the depth.
	shallow := delivery(t, nested(1000), "application/json", repository.WebhookBinding{Path: "p"})
	if _, ok := shallow.Body.(map[string]any); !ok {
		t.Fatalf("1000-deep body = %T, want an object", shallow.Body)
	}
	brackets := `{"text":"` + strings.Repeat("[{", 5000) + `"}`
	if decoded, ok := delivery(t, brackets, "application/json", repository.WebhookBinding{Path: "p"}).Body.(map[string]any); !ok || decoded["text"] != strings.Repeat("[{", 5000) {
		t.Fatal("brackets inside a string must not count toward the depth")
	}
	escaped := `{"text":"\"` + strings.Repeat("[", 2000) + `"}`
	if _, ok := delivery(t, escaped, "application/json", repository.WebhookBinding{Path: "p"}).Body.(map[string]any); !ok {
		t.Fatal("an escaped quote must not end the string for the depth count")
	}
}
