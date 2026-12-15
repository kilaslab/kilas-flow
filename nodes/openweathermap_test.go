package nodes_test

// The OpenWeatherMap node against an in-process stand-in for the data API.
// The stand-in answers as the API does: the key in appid, the place in one of
// q, id, lat/lon or zip, a JSON object back, and {"cod","message"} on a
// refusal.

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/ai"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/interop/n8n"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/safehttp"
	"github.com/kilaslab/kilas-flow/internal/sqlnode"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

const owmKey = "owm-test-key-5f3a9c"

// owmRequest is one request the stand-in received.
type owmRequest struct {
	Path   string
	Query  url.Values
	Header http.Header
}

type owmStub struct {
	*httptest.Server
	mu       sync.Mutex
	requests []owmRequest
}

// newOWMStub answers each request with what answer returns. The default
// answer is a current-weather or forecast body naming the place it was asked
// for, so a test can see which item an output came from.
func newOWMStub(t *testing.T, answer func(request owmRequest) (int, string)) *owmStub {
	t.Helper()
	if answer == nil {
		answer = owmAnswer
	}
	stub := &owmStub{}
	stub.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		seen := owmRequest{Path: r.URL.Path, Query: r.URL.Query(), Header: r.Header.Clone()}
		stub.mu.Lock()
		stub.requests = append(stub.requests, seen)
		stub.mu.Unlock()
		if seen.Query.Get("appid") != owmKey {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = io.WriteString(w, `{"cod":401,"message":"Invalid API key. Please see https://openweathermap.org/faq#error401 for more info."}`)
			return
		}
		status, body := answer(seen)
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	}))
	t.Cleanup(stub.Close)
	return stub
}

func owmAnswer(request owmRequest) (int, string) {
	place := request.Query.Get("q") + request.Query.Get("id") + request.Query.Get("zip") + request.Query.Get("lat")
	encoded, _ := json.Marshal(place)
	if strings.HasSuffix(request.Path, "/forecast") {
		return http.StatusOK, `{"cod":"200","cnt":2,"list":[{"dt":1,"main":{"temp":11.5}},{"dt":2,"main":{"temp":12}}],"city":{"name":` + string(encoded) + `}}`
	}
	return http.StatusOK, `{"cod":200,"name":` + string(encoded) + `,"main":{"temp":12.3},"weather":[{"description":"light rain"}]}`
}

func (stub *owmStub) received() []owmRequest {
	stub.mu.Lock()
	defer stub.mu.Unlock()
	return append([]owmRequest(nil), stub.requests...)
}

// policy grants the stand-in alone, never allow_private_networks.
func (stub *owmStub) policy(t *testing.T) safehttp.Policy {
	t.Helper()
	policy := safehttp.DefaultPolicy()
	if policy.AllowPrivateNetworks {
		t.Fatal("the default policy allows private networks, which would make these tests prove nothing")
	}
	policy.AllowedPrivateEndpoints = []string{strings.TrimPrefix(stub.URL, "http://")}
	return policy
}

func (stub *owmStub) executor(t *testing.T) *nodes.OpenWeatherMapExecutor {
	t.Helper()
	return nodes.NewOpenWeatherMapExecutorAt(stub.policy(t), stub.URL+"/data/2.5")
}

func (stub *owmStub) request() engine.Request {
	return engine.Request{Credentials: chatCredentials{"cred": engine.Credential{
		Name: "OpenWeatherMap account", Type: nodes.OpenWeatherMapCredentialType,
		Fields: map[string]string{"accessToken": owmKey}, AllowedDomains: []string{httptestHost(stub.URL)},
	}}}
}

func owmIR(parameters map[string]any) workflow.IRNode {
	return workflow.IRNode{
		ID: "owm", Name: "Weather", Type: nodes.OpenWeatherMapNodeType, TypeVersion: workflow.V(1),
		Parameters: parameters, Credentials: map[string]string{nodes.OpenWeatherMapCredentialType: "cred"},
	}
}

// owmQuery is a request's query without the key, for comparing the rest.
func owmQuery(request owmRequest) map[string]string {
	flat := map[string]string{}
	for key, values := range request.Query {
		if key != "appid" {
			flat[key] = strings.Join(values, "|")
		}
	}
	return flat
}

// The shape every template in the corpus has: a city name and nothing else.
// What n8n left out is n8n's default here too: the current weather, in metric
// units, by city name, with no language.
func TestOpenWeatherMapReadsTheCurrentWeatherWithN8NDefaults(t *testing.T) {
	t.Parallel()
	stub := newOWMStub(t, nil)

	output, err := stub.executor(t).Execute(context.Background(), owmIR(map[string]any{"cityName": "berlin,de"}), oneItem(), stub.request())
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	requests := stub.received()
	if len(requests) != 1 {
		t.Fatalf("the stand-in received %d requests, want 1", len(requests))
	}
	got := requests[0]
	if got.Path != "/data/2.5/weather" {
		t.Errorf("path = %q, want /data/2.5/weather", got.Path)
	}
	if want := map[string]string{"units": "metric", "q": "berlin,de"}; !reflect.DeepEqual(owmQuery(got), want) {
		t.Errorf("query = %v, want %v", owmQuery(got), want)
	}
	if values := got.Query["appid"]; len(values) != 1 || values[0] != owmKey {
		t.Errorf("appid = %v, want the key once", values)
	}
	for name, values := range got.Header {
		for _, value := range values {
			if strings.Contains(value, owmKey) {
				t.Errorf("the key was also sent in header %s", name)
			}
		}
	}
	if len(output) != 1 || len(output[0]) != 1 {
		t.Fatalf("output = %#v, want one item on one output", output)
	}
	item := output[0][0].JSON
	if item["name"] != "berlin,de" || item["cod"] != float64(200) {
		t.Errorf("item = %#v, want the API's answer as it came", item)
	}
	if main, _ := item["main"].(map[string]any); main["temp"] != 12.3 {
		t.Errorf("item.main = %#v, want the temperature carried", item["main"])
	}
}

func TestOpenWeatherMapNamesThePlaceEachWayN8NDoes(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name       string
		parameters map[string]any
		want       map[string]string
	}{
		{"city name keeps its country", map[string]any{"locationSelection": "cityName", "cityName": " paris,fr "},
			map[string]string{"q": "paris,fr"}},
		{"city ID as n8n stores it, a number", map[string]any{"locationSelection": "cityId", "cityId": float64(2950159), "cityName": "ignored"},
			map[string]string{"id": "2950159"}},
		{"city ID an expression gave as text", map[string]any{"locationSelection": "cityId", "cityId": "2643743"},
			map[string]string{"id": "2643743"}},
		{"city ID left at n8n's default", map[string]any{"locationSelection": "cityId"},
			map[string]string{"id": "160001123"}},
		{"coordinates as n8n stores them, text", map[string]any{"locationSelection": "coordinates", "latitude": "52.52", "longitude": "13.39"},
			map[string]string{"lat": "52.52", "lon": "13.39"}},
		{"coordinates an expression gave as numbers", map[string]any{"locationSelection": "coordinates", "latitude": -6.2, "longitude": float64(106)},
			map[string]string{"lat": "-6.2", "lon": "106"}},
		{"zip code with its country", map[string]any{"locationSelection": "zipCode", "zipCode": "10115,de"},
			map[string]string{"zip": "10115,de"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			stub := newOWMStub(t, nil)
			if _, err := stub.executor(t).Execute(context.Background(), owmIR(test.parameters), oneItem(), stub.request()); err != nil {
				t.Fatalf("Execute() error = %v", err)
			}
			requests := stub.received()
			if len(requests) != 1 {
				t.Fatalf("the stand-in received %d requests, want 1", len(requests))
			}
			want := map[string]string{"units": "metric"}
			for key, value := range test.want {
				want[key] = value
			}
			if got := owmQuery(requests[0]); !reflect.DeepEqual(got, want) {
				t.Errorf("query = %v, want %v and nothing for the other location modes", got, want)
			}
		})
	}
}

func TestOpenWeatherMapSendsEachUnitSystem(t *testing.T) {
	t.Parallel()
	for _, format := range []string{"metric", "imperial", "standard"} {
		t.Run(format, func(t *testing.T) {
			t.Parallel()
			stub := newOWMStub(t, nil)
			if _, err := stub.executor(t).Execute(context.Background(), owmIR(map[string]any{"format": format, "cityName": "oslo"}), oneItem(), stub.request()); err != nil {
				t.Fatalf("Execute() error = %v", err)
			}
			if requests := stub.received(); len(requests) != 1 || requests[0].Query.Get("units") != format {
				t.Fatalf("requests = %#v, want one with units=%s", requests, format)
			}
		})
	}
}

func TestOpenWeatherMapReadsTheForecastWithALanguage(t *testing.T) {
	t.Parallel()
	stub := newOWMStub(t, nil)

	output, err := stub.executor(t).Execute(context.Background(), owmIR(map[string]any{
		"operation": "5DayForecast", "format": "imperial", "cityName": "jakarta,id", "language": "id",
	}), oneItem(), stub.request())
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	requests := stub.received()
	if len(requests) != 1 || requests[0].Path != "/data/2.5/forecast" {
		t.Fatalf("requests = %#v, want one to /data/2.5/forecast", requests)
	}
	if want := map[string]string{"units": "imperial", "q": "jakarta,id", "lang": "id"}; !reflect.DeepEqual(owmQuery(requests[0]), want) {
		t.Errorf("query = %v, want %v", owmQuery(requests[0]), want)
	}
	// The forecast stays one item holding the list, as n8n emits it.
	if len(output[0]) != 1 {
		t.Fatalf("output = %#v, want one item for the one input item", output[0])
	}
	if list, _ := output[0][0].JSON["list"].([]any); len(list) != 2 {
		t.Errorf("item = %#v, want the forecast list kept whole", output[0][0].JSON)
	}
}

// A place that is empty, or not a place, fails before anything is sent: the
// API would only answer 400, and a request for nothing is still a paid call.
func TestOpenWeatherMapRefusesAMissingPlaceWithoutCallingTheAPI(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name       string
		parameters map[string]any
		want       string
	}{
		{"no city", map[string]any{}, "the city name is empty"},
		{"a blank city", map[string]any{"cityName": "   "}, "the city name is empty"},
		{"a city an expression left empty", map[string]any{"cityName": map[string]any{"mode": "expression", "value": "{{ $json.missing }}"}}, "the city name is empty"},
		{"an empty zip code", map[string]any{"locationSelection": "zipCode", "zipCode": ""}, "the zip code is empty"},
		{"no longitude", map[string]any{"locationSelection": "coordinates", "latitude": "1"}, "the longitude is empty"},
		{"a latitude that is not a number", map[string]any{"locationSelection": "coordinates", "latitude": "north", "longitude": "1"}, `the latitude "north" is not a number`},
		{"a latitude past the pole", map[string]any{"locationSelection": "coordinates", "latitude": "91", "longitude": "1"}, "outside -90 to 90"},
		{"a city ID of zero", map[string]any{"locationSelection": "cityId", "cityId": float64(0)}, "not a positive whole number"},
		{"a fractional city ID", map[string]any{"locationSelection": "cityId", "cityId": 12.5}, "not a positive whole number"},
		{"a city ID that is a word", map[string]any{"locationSelection": "cityId", "cityId": "berlin"}, `the city ID "berlin" is not a number`},
		{"an unknown location mode", map[string]any{"locationSelection": "postcode", "cityName": "x"}, `location selection "postcode"`},
		{"an unknown operation", map[string]any{"operation": "hourly", "cityName": "x"}, `operation "hourly"`},
		{"an unknown format", map[string]any{"format": "kelvin", "cityName": "x"}, `format "kelvin"`},
		// A value an expression turned into a list or an object is not one
		// place, and would otherwise reach the API as its JSON text.
		{"a city that is a list", map[string]any{"cityName": []any{"berlin", "de"}}, "the city name is a list, not a single value"},
		{"a city that is an object", map[string]any{"cityName": map[string]any{"name": "berlin"}}, "the city name is an object, not a single value"},
		{"a city ID that is a list", map[string]any{"locationSelection": "cityId", "cityId": []any{float64(2950159)}}, "the city ID is a list, not a single value"},
		{"a zip code that is an object", map[string]any{"locationSelection": "zipCode", "zipCode": map[string]any{"zip": "10115"}}, "the zip code is an object, not a single value"},
		{"a latitude that is a list", map[string]any{"locationSelection": "coordinates", "latitude": []any{"52.5"}, "longitude": "13.4"}, "the latitude is a list, not a single value"},
		{"a longitude that is an object", map[string]any{"locationSelection": "coordinates", "latitude": "52.5", "longitude": map[string]any{"lon": 13.4}}, "the longitude is an object, not a single value"},
		{"a language that is a list", map[string]any{"cityName": "berlin", "language": []any{"de", "en"}}, "the language is a list, not a single value"},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			stub := newOWMStub(t, nil)
			_, err := stub.executor(t).Execute(context.Background(), owmIR(test.parameters), oneItem(), stub.request())
			if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("Execute() error = %v, want one saying %q", err, test.want)
			}
			if !strings.Contains(err.Error(), `node "Weather"`) {
				t.Errorf("error %q does not name the node", err)
			}
			if requests := stub.received(); len(requests) != 0 {
				t.Errorf("the stand-in received %d requests, want none", len(requests))
			}
		})
	}
}

// The shape the review found: an expression that picks a whole field of the
// item rather than one value of it. Both the plain-template and the marker
// form are refused before any call.
func TestOpenWeatherMapRefusesAPlaceAnExpressionMadeAList(t *testing.T) {
	t.Parallel()
	input := workflow.NodeInput{"main": {{JSON: map[string]any{"place": []any{"berlin", "de"}, "where": map[string]any{"lat": 52.5}}}}}
	for _, test := range []struct {
		name       string
		parameters map[string]any
		want       string
	}{
		{"a marker", map[string]any{"cityName": map[string]any{"mode": "expression", "value": "{{ $json.place }}"}}, "the city name is a list, not a single value"},
		{"a plain template", map[string]any{"cityName": "{{ $json.place }}"}, "the city name is a list, not a single value"},
		{"an object", map[string]any{"locationSelection": "coordinates", "latitude": "{{ $json.where }}", "longitude": "1"}, "the latitude is an object, not a single value"},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			stub := newOWMStub(t, nil)
			_, err := stub.executor(t).Execute(context.Background(), owmIR(test.parameters), input, stub.request())
			if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("Execute() error = %v, want one saying %q", err, test.want)
			}
			if requests := stub.received(); len(requests) != 0 {
				t.Errorf("the stand-in received %d requests, want none", len(requests))
			}
		})
	}
}

// A refusal fails the item with the status and the API's own message, and
// never with the key, even when the answer quotes it back.
func TestOpenWeatherMapReportsARefusalWithoutTheKey(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name   string
		status int
		body   string
		want   []string
	}{
		{"a city the API does not know", http.StatusNotFound, `{"cod":"404","message":"city not found"}`,
			[]string{"answered 404", "current weather", "city not found"}},
		{"a limit reached", http.StatusTooManyRequests, `{"cod":429,"message":"Your account is temporary blocked due to exceeding of requests limitation of your subscription type."}`,
			[]string{"answered 429", "used up its calls"}},
		{"an answer that quotes the key", http.StatusBadRequest, `{"cod":"400","message":"bad request for appid=` + owmKey + `"}`,
			[]string{"answered 400", "appid=[redacted]"}},
		{"a gateway page that is not JSON", http.StatusBadGateway, `<html>bad gateway ` + owmKey + `</html>`,
			[]string{"answered 502", "bad gateway"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			stub := newOWMStub(t, func(owmRequest) (int, string) { return test.status, test.body })
			_, err := stub.executor(t).Execute(context.Background(), owmIR(map[string]any{"cityName": "atlantis"}), oneItem(), stub.request())
			if err == nil {
				t.Fatal("Execute() error = nil, want the refusal reported")
			}
			for _, want := range test.want {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("error %q does not say %q", err, want)
				}
			}
			if strings.Contains(err.Error(), owmKey) {
				t.Errorf("error %q echoes the key", err)
			}
		})
	}

	// A key the API does not accept says where to look.
	stub := newOWMStub(t, nil)
	request := stub.request()
	credential := request.Credentials.(chatCredentials)["cred"]
	credential.Fields = map[string]string{"accessToken": "revoked-key-77"}
	request.Credentials = chatCredentials{"cred": credential}
	_, err := stub.executor(t).Execute(context.Background(), owmIR(map[string]any{"operation": "5DayForecast", "cityName": "rome"}), oneItem(), request)
	if err == nil || !strings.Contains(err.Error(), "answered 401 to a read of the 5 day forecast") || !strings.Contains(err.Error(), "check the API key") {
		t.Fatalf("Execute() error = %v, want the 401 explained", err)
	}
	if strings.Contains(err.Error(), "revoked-key-77") {
		t.Errorf("error %q echoes the key", err)
	}
}

// Every parameter is resolved for its own item: three items, three places,
// three answers paired back to the items they came from.
func TestOpenWeatherMapResolvesExpressionsPerItem(t *testing.T) {
	t.Parallel()
	stub := newOWMStub(t, nil)
	input := workflow.NodeInput{"main": {
		{JSON: map[string]any{"city": "berlin,de", "lang": "de"}},
		{JSON: map[string]any{"city": "paris,fr", "lang": "fr"}},
		{JSON: map[string]any{"city": "jakarta,id", "lang": "id"}},
	}}
	output, err := stub.executor(t).Execute(context.Background(), owmIR(map[string]any{
		"cityName": map[string]any{"mode": "expression", "value": "{{ $json.city }}"},
		"language": "{{ $json.lang }}",
	}), input, stub.request())
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	requests := stub.received()
	if len(requests) != 3 {
		t.Fatalf("the stand-in received %d requests, want 3", len(requests))
	}
	for index, want := range []struct{ city, lang string }{{"berlin,de", "de"}, {"paris,fr", "fr"}, {"jakarta,id", "id"}} {
		if requests[index].Query.Get("q") != want.city || requests[index].Query.Get("lang") != want.lang {
			t.Errorf("request %d query = %v, want q=%s lang=%s", index, requests[index].Query, want.city, want.lang)
		}
		if output[0][index].JSON["name"] != want.city {
			t.Errorf("output %d = %#v, want the answer for %s", index, output[0][index].JSON, want.city)
		}
	}
}

// The key goes only where the credential may go. A credential confined to
// another host is refused before the request leaves, and the egress policy
// still decides whether the API's address may be reached at all.
func TestOpenWeatherMapHoldsTheKeyToItsScopeAndThePolicy(t *testing.T) {
	t.Parallel()
	stub := newOWMStub(t, nil)
	request := stub.request()
	credential := request.Credentials.(chatCredentials)["cred"]
	credential.AllowedDomains = []string{"api.openweathermap.org"}
	request.Credentials = chatCredentials{"cred": credential}
	_, err := stub.executor(t).Execute(context.Background(), owmIR(map[string]any{"cityName": "lima"}), oneItem(), request)
	if want := `credential "OpenWeatherMap account" is not allowed for host "127.0.0.1"`; err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("Execute() error = %v, want the credential's scope refusal saying %q", err, want)
	}
	if requests := stub.received(); len(requests) != 0 {
		t.Fatalf("the stand-in received %d requests, want none", len(requests))
	}

	closed := nodes.NewOpenWeatherMapExecutorAt(safehttp.DefaultPolicy(), stub.URL+"/data/2.5")
	_, err = closed.Execute(context.Background(), owmIR(map[string]any{"cityName": "lima"}), oneItem(), stub.request())
	if want := "request target is not allowed: loopback address 127.0.0.1"; err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("Execute() error = %v, want the egress policy's refusal saying %q", err, want)
	}
	if strings.Contains(err.Error(), owmKey) || strings.Contains(err.Error(), "appid") {
		t.Errorf("error %q carries the key or the query it rides in", err)
	}
	if requests := stub.received(); len(requests) != 0 {
		t.Fatalf("the stand-in received %d requests past the policy, want none", len(requests))
	}

	// And with no credential attached the node says so instead of sending an
	// unsigned request.
	bare := owmIR(map[string]any{"cityName": "lima"})
	bare.Credentials = nil
	if _, err := stub.executor(t).Execute(context.Background(), bare, oneItem(), stub.request()); err == nil || !strings.Contains(err.Error(), "openWeatherMapApi") {
		t.Fatalf("Execute() error = %v, want the missing credential named", err)
	}
}

// A server that cannot be reached fails the item with the transport's
// reason and an address with the query, and so the key, taken out.
func TestOpenWeatherMapReportsAnUnreachableServerWithoutTheKey(t *testing.T) {
	t.Parallel()
	stub := newOWMStub(t, nil)
	executor := stub.executor(t)
	request := stub.request()
	stub.Close()

	_, err := executor.Execute(context.Background(), owmIR(map[string]any{"cityName": "lima"}), oneItem(), request)
	if err == nil {
		t.Fatal("Execute() error = nil, want the unreachable server reported")
	}
	for _, want := range []string{`node "Weather"`, "OpenWeatherMap could not be reached", "connection refused"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q does not say %q", err, want)
		}
	}
	if strings.Contains(err.Error(), owmKey) || strings.Contains(err.Error(), "appid") {
		t.Errorf("error %q carries the key or the query it rides in", err)
	}
}

// A 2xx answer is the item only when it is one JSON object; anything else
// fails the item rather than becoming an item that is not one.
func TestOpenWeatherMapRefusesASuccessThatIsNotAJSONObject(t *testing.T) {
	t.Parallel()
	for _, test := range []struct{ name, body string }{
		{"a list", `[{"name":"lima"}]`},
		{"null", `null`},
		{"text", `service temporarily unavailable`},
		{"a number", `42`},
		{"empty", ``},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			stub := newOWMStub(t, func(owmRequest) (int, string) { return http.StatusOK, test.body })
			output, err := stub.executor(t).Execute(context.Background(), owmIR(map[string]any{"cityName": "lima"}), oneItem(), stub.request())
			if want := `node "Weather": OpenWeatherMap answered 200 with something other than a JSON object`; err == nil || err.Error() != want {
				t.Fatalf("Execute() = %#v, %v; want the error %q", output, err, want)
			}
		})
	}
}

// An answer past the egress policy's size limit fails the item instead of
// being cut to a prefix that might still parse.
func TestOpenWeatherMapRefusesAnOverSizeAnswer(t *testing.T) {
	t.Parallel()
	stub := newOWMStub(t, func(owmRequest) (int, string) {
		return http.StatusOK, `{"cod":200,"name":"lima","padding":"` + strings.Repeat("x", 4096) + `"}`
	})
	policy := stub.policy(t)
	policy.MaxResponseBytes = 1024
	executor := nodes.NewOpenWeatherMapExecutorAt(policy, stub.URL+"/data/2.5")
	_, err := executor.Execute(context.Background(), owmIR(map[string]any{"cityName": "lima"}), oneItem(), stub.request())
	if want := `node "Weather": the OpenWeatherMap answer exceeds the configured size limit`; err == nil || err.Error() != want {
		t.Fatalf("Execute() error = %v, want %q", err, want)
	}
	if requests := stub.received(); len(requests) != 1 {
		t.Errorf("the stand-in received %d requests, want 1", len(requests))
	}

	// The same answer under the limit is the item, so the limit and not the
	// body is what failed it.
	policy.MaxResponseBytes = 1 << 20
	output, err := nodes.NewOpenWeatherMapExecutorAt(policy, stub.URL+"/data/2.5").
		Execute(context.Background(), owmIR(map[string]any{"cityName": "lima"}), oneItem(), stub.request())
	if err != nil || output[0][0].JSON["name"] != "lima" {
		t.Fatalf("Execute() = %#v, %v; want the answer under a larger limit", output, err)
	}
}

func TestOpenWeatherMapValidatesItsSelectors(t *testing.T) {
	t.Parallel()
	catalog := node.NewRegistry()
	if err := nodes.RegisterAll(catalog); err != nil {
		t.Fatalf("RegisterAll() error = %v", err)
	}
	definition, found := catalog.Lookup(nodes.OpenWeatherMapNodeType, workflow.V(1))
	if !found || definition.Validate == nil {
		t.Fatalf("the OpenWeatherMap node is not registered with a validator")
	}
	for _, parameters := range []map[string]any{
		{"cityName": "x"},
		{"operation": "5DayForecast", "format": "standard", "locationSelection": "zipCode", "zipCode": "1"},
		{"operation": map[string]any{"mode": "expression", "value": "{{ $json.op }}"}},
		// A plain string holding {{ is resolved as an expression when the
		// node runs, so it is judged then and not refused as a literal here.
		{"operation": "{{ $json.op }}"},
		{"format": "={{ $json.units }}", "locationSelection": "{{ $json.how }}"},
	} {
		if err := definition.Validate(workflow.Node{Parameters: parameters}); err != nil {
			t.Errorf("Validate(%v) = %v, want it accepted", parameters, err)
		}
	}
	for _, test := range []struct {
		parameters map[string]any
		want       string
	}{
		{map[string]any{"operation": "hourly"}, `no operation "hourly"; it reads currentWeather or 5DayForecast`},
		{map[string]any{"format": "kelvin"}, `no format "kelvin"; it returns units in imperial, metric or standard`},
		{map[string]any{"locationSelection": "postcode"}, `no location selection "postcode"; it takes cityName, cityId, coordinates or zipCode`},
		// An expression in one selector does not excuse a literal another
		// selector cannot run.
		{map[string]any{"operation": "{{ $json.op }}", "format": "kelvin"}, `no format "kelvin"`},
	} {
		err := definition.Validate(workflow.Node{Parameters: test.parameters})
		if err == nil || !strings.Contains(err.Error(), test.want) {
			t.Errorf("Validate(%v) = %v, want one saying %q", test.parameters, err, test.want)
		}
	}
}

// A workflow whose operation is a plain {{ }} string, as an editor or the API
// may save it, compiles, and each item then runs the operation its own value
// names.
func TestOpenWeatherMapCompilesAndRunsAnOperationWrittenAsATemplate(t *testing.T) {
	t.Parallel()
	catalog := node.NewRegistry()
	if err := nodes.RegisterAll(catalog); err != nil {
		t.Fatalf("RegisterAll() error = %v", err)
	}
	parameters := map[string]any{"operation": "{{ $json.op }}", "cityName": "{{ $json.city }}"}
	document := workflow.Document{
		SchemaVersion: workflow.CurrentSchemaVersion, ID: "wf_owm_template", Name: "Weather", Settings: map[string]any{},
		Nodes: []workflow.Node{
			{ID: "trigger", Name: "Manual Trigger", Type: "kilasflow.manual", TypeVersion: workflow.V(1)},
			{
				ID: "owm", Name: "Weather", Type: nodes.OpenWeatherMapNodeType, TypeVersion: workflow.V(1),
				Parameters: parameters, Credentials: map[string]string{nodes.OpenWeatherMapCredentialType: "cred"},
			},
		},
		Connections: []workflow.Connection{{
			ID: "c", Kind: workflow.ConnectionMain,
			Source: workflow.Endpoint{NodeID: "trigger", Port: "main"}, Target: workflow.Endpoint{NodeID: "owm", Port: "main"},
		}},
	}
	if _, err := workflow.Compile(document, catalog); err != nil {
		t.Fatalf("Compile() error = %v, want an operation written as a template accepted", err)
	}

	stub := newOWMStub(t, nil)
	input := workflow.NodeInput{"main": {
		{JSON: map[string]any{"op": "currentWeather", "city": "oslo"}},
		{JSON: map[string]any{"op": "5DayForecast", "city": "lima"}},
	}}
	if _, err := stub.executor(t).Execute(context.Background(), owmIR(parameters), input, stub.request()); err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	requests := stub.received()
	if len(requests) != 2 || requests[0].Path != "/data/2.5/weather" || requests[1].Path != "/data/2.5/forecast" {
		t.Fatalf("requests = %#v, want the current weather for the first item and the forecast for the second", requests)
	}

	// And a template whose value is not an operation fails that item at run
	// time, naming what it came out as.
	bad := workflow.NodeInput{"main": {{JSON: map[string]any{"op": "hourly", "city": "oslo"}}}}
	if _, err := stub.executor(t).Execute(context.Background(), owmIR(parameters), bad, stub.request()); err == nil ||
		!strings.Contains(err.Error(), `the operation "hourly" is not one this node runs`) {
		t.Fatalf("Execute() error = %v, want the resolved operation refused", err)
	}
}

// Every operation the editor offers reads an endpoint of its own.
func TestOpenWeatherMapEveryOperationHasAnEndpoint(t *testing.T) {
	t.Parallel()
	paths := map[string]bool{}
	for _, operation := range nodes.OpenWeatherMapSelectorValues("operation") {
		stub := newOWMStub(t, nil)
		if _, err := stub.executor(t).Execute(context.Background(), owmIR(map[string]any{"operation": operation, "cityName": "x"}), oneItem(), stub.request()); err != nil {
			t.Fatalf("Execute(%s) error = %v", operation, err)
		}
		requests := stub.received()
		if len(requests) != 1 {
			t.Fatalf("operation %s sent %d requests, want 1", operation, len(requests))
		}
		paths[requests[0].Path] = true
	}
	if want := len(nodes.OpenWeatherMapSelectorValues("operation")); len(paths) != want || want == 0 {
		t.Errorf("paths = %v, want %d distinct ones", paths, want)
	}
}

// A workflow as n8n writes one, imported and run through the engine: three
// places, the middle one unknown to the API, with the node set to continue on
// failure. The two good places come out as answers, the bad one as an error
// item in its place, and nothing anywhere carries the key.
func TestAnImportedOpenWeatherMapWorkflowContinuesPastAFailedItem(t *testing.T) {
	t.Parallel()
	const imported = `{
	  "name": "Weather for three cities",
	  "nodes": [
	    {"id":"a","name":"Start","type":"n8n-nodes-base.manualTrigger","typeVersion":1,"position":[0,0],"parameters":{}},
	    {"id":"b","name":"Cities","type":"n8n-nodes-base.set","typeVersion":3.4,"position":[200,0],"parameters":{
	      "assignments":{"assignments":[{"id":"1","name":"cities","type":"array","value":["berlin,de","atlantis","paris,fr"]}]},"options":{}}},
	    {"id":"c","name":"One Per City","type":"n8n-nodes-base.splitOut","typeVersion":1,"position":[400,0],"parameters":{"fieldToSplitOut":"cities"}},
	    {"id":"d","name":"Weather","type":"n8n-nodes-base.openWeatherMap","typeVersion":1,"position":[600,0],
	     "onError":"continueRegularOutput",
	     "parameters":{"cityName":"={{ $json.cities }}"},
	     "credentials":{"openWeatherMapApi":{"id":"1","name":"OpenWeatherMap account"}}}
	  ],
	  "connections": {
	    "Start": {"main": [[{"node":"Cities","type":"main","index":0}]]},
	    "Cities": {"main": [[{"node":"One Per City","type":"main","index":0}]]},
	    "One Per City": {"main": [[{"node":"Weather","type":"main","index":0}]]}
	  }
	}`
	catalog := node.NewRegistry()
	if err := nodes.RegisterAll(catalog); err != nil {
		t.Fatalf("RegisterAll() error = %v", err)
	}
	result, err := n8n.Import([]byte(imported), catalog)
	if err != nil {
		t.Fatalf("Import() error = %v", err)
	}
	for _, issue := range result.Unsupported {
		// A credential always imports unbound, and is attached below.
		if issue.Severity == n8n.SeverityBlocking && issue.Field != "credentials" {
			t.Errorf("blocking issue on %q (%s): %s", issue.NodeName, issue.Field, issue.Reason)
		}
	}
	document := result.Document
	document.ID = "wf_owm"
	weatherID := ""
	for index, candidate := range document.Nodes {
		if candidate.Name == "Weather" {
			if candidate.Type != nodes.OpenWeatherMapNodeType {
				t.Fatalf("the OpenWeatherMap node imported as %q", candidate.Type)
			}
			weatherID = candidate.ID
			document.Nodes[index].Credentials = map[string]string{nodes.OpenWeatherMapCredentialType: "cred"}
		}
	}
	ir, err := workflow.Compile(document, catalog)
	if err != nil {
		t.Fatalf("Compile() error = %v", err)
	}

	stub := newOWMStub(t, func(request owmRequest) (int, string) {
		if request.Query.Get("q") == "atlantis" {
			return http.StatusNotFound, `{"cod":"404","message":"city not found"}`
		}
		return owmAnswer(request)
	})
	policy := stub.policy(t)
	composed := engine.NewRegistry()
	if err := nodes.RegisterExecutors(composed, policy, sqlnode.Guard{}, ai.NewLoopRuntime(), nil, nil); err != nil {
		t.Fatalf("RegisterExecutors() error = %v", err)
	}
	executors := engine.NewRegistry()
	for _, id := range composed.Registered() {
		executor, _ := composed.Lookup(id)
		if id == nodes.OpenWeatherMapExecutorID {
			executor = nodes.NewOpenWeatherMapExecutorAt(policy, stub.URL+"/data/2.5")
		}
		if err := executors.Register(id, executor); err != nil {
			t.Fatalf("Register(%s) error = %v", id, err)
		}
	}
	run, err := engine.NewRunner(executors).Run(context.Background(), ir, engine.Request{
		Input: workflow.Item{JSON: map[string]any{}}, Credentials: stub.request().Credentials,
	})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if requests := stub.received(); len(requests) != 3 {
		t.Fatalf("the stand-in received %d requests, want one per city", len(requests))
	}
	var weather *engine.NodeRun
	for index := range run.NodeRuns {
		if run.NodeRuns[index].NodeID == weatherID {
			weather = &run.NodeRuns[index]
		}
	}
	if weather == nil || len(weather.Output) == 0 || len(weather.Output[0]) != 3 {
		t.Fatalf("the Weather node's run = %#v, want three items out", weather)
	}
	items := weather.Output[0]
	if items[0].JSON["name"] != "berlin,de" || items[2].JSON["name"] != "paris,fr" {
		t.Errorf("items = %#v, want the two good cities' answers in their places", items)
	}
	failure, _ := items[1].JSON["error"].(map[string]any)
	if message, _ := failure["message"].(string); !strings.Contains(message, "city not found") || !strings.Contains(message, "404") {
		t.Errorf("the failed item = %#v, want an error item saying the city was not found", items[1].JSON)
	}
	encoded, _ := json.Marshal(run.NodeRuns)
	if strings.Contains(string(encoded), owmKey) {
		t.Error("the run's record carries the API key")
	}
}
