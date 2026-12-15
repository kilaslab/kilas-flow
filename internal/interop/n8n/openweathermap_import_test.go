package n8n_test

// n8n's OpenWeatherMap node imports onto the native one and goes back out as
// it came. The fixtures are written here in the shapes the template corpus
// holds (version 1, a city name or an expression for one, nothing else) and
// in the shapes n8n's form can produce besides.

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/interop/n8n"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

const owmN8NType = "n8n-nodes-base.openWeatherMap"

// owmFixture is one OpenWeatherMap node named Weather behind a manual
// trigger, with an OpenWeatherMap credential as n8n writes the reference.
func owmFixture(typeVersion float64, parameters string) string {
	return `{
	  "name": "Weather",
	  "nodes": [
	    {"id":"a","name":"Manual","type":"n8n-nodes-base.manualTrigger","typeVersion":1,"position":[0,0],"parameters":{}},
	    {"id":"b","name":"Weather","type":"` + owmN8NType + `","typeVersion":` + jsonNumber(typeVersion) + `,"position":[220,0],
	     "parameters":` + parameters + `,
	     "credentials":{"openWeatherMapApi":{"id":"7","name":"OpenWeatherMap account"}}}
	  ],
	  "connections": {"Manual": {"main": [[{"node":"Weather","type":"main","index":0}]]}}
	}`
}

// owmIssues are the import's issues on the Weather node, apart from the
// unbound credential every import reports.
func owmIssues(result n8n.ImportResult) []n8n.ImportIssue {
	var issues []n8n.ImportIssue
	for _, issue := range result.Unsupported {
		if issue.NodeName == "Weather" && issue.Field != "credentials" {
			issues = append(issues, issue)
		}
	}
	return issues
}

// owmExported exports a document and returns the Weather node as n8n gets it.
func owmExported(t *testing.T, document workflow.Document) n8n.Node {
	t.Helper()
	exported, err := n8n.Export(document, registry(t))
	if err != nil {
		t.Fatalf("Export() error = %v", err)
	}
	for _, issue := range exported.Lossy {
		if issue.NodeName == "Weather" {
			t.Errorf("export issue on the Weather node: %#v", issue)
		}
	}
	for _, candidate := range exported.Document.Nodes {
		if candidate.Name == "Weather" {
			return candidate
		}
	}
	t.Fatal("the export has no Weather node")
	return n8n.Node{}
}

// decodeParameters reads a fixture's parameters as n8n's JSON decodes them.
func decodeParameters(t *testing.T, parameters string) map[string]any {
	t.Helper()
	var decoded map[string]any
	if err := json.Unmarshal([]byte(parameters), &decoded); err != nil {
		t.Fatalf("decode %s: %v", parameters, err)
	}
	return decoded
}

// The mirrored type is the node's, and the node's defaults are n8n's: an
// import leaves out what n8n left out, so the two must agree or a template
// that never set them would run differently here.
func TestOpenWeatherMapImportAgreesWithTheNode(t *testing.T) {
	t.Parallel()
	if n8n.OpenWeatherMapNodeType != nodes.OpenWeatherMapNodeType {
		t.Fatalf("n8n.OpenWeatherMapNodeType = %q, nodes.OpenWeatherMapNodeType = %q", n8n.OpenWeatherMapNodeType, nodes.OpenWeatherMapNodeType)
	}
	definition, found := registry(t).Get(nodes.OpenWeatherMapNodeType, workflow.V(1))
	if !found {
		t.Fatal("the OpenWeatherMap node is not registered")
	}
	defaults := map[string]any{}
	for _, parameter := range definition.Parameters {
		defaults[parameter.Key] = parameter.Default
	}
	for key, want := range map[string]any{
		"operation": "currentWeather", "format": "metric", "locationSelection": "cityName", "cityId": 160001123,
	} {
		if defaults[key] != want {
			t.Errorf("default %s = %#v, want n8n's %#v", key, defaults[key], want)
		}
	}
	if len(definition.Credentials) != 1 || definition.Credentials[0].Type != "openWeatherMapApi" {
		t.Errorf("credentials = %#v, want n8n's openWeatherMapApi", definition.Credentials)
	}
}

// The corpus's three shapes: a city with a country, a bare city, and a city
// from an expression. Each imports with nothing to fix but the credential,
// keeps exactly the parameters it had, and exports back to the same JSON.
func TestOpenWeatherMapCorpusShapesImportAndRoundTrip(t *testing.T) {
	t.Parallel()
	for _, parameters := range []string{
		`{"cityName":"berlin,de"}`,
		`{"cityName":"berlin"}`,
		`{"cityName":"={{ $json.message.text.split(' ')[1] }}"}`,
	} {
		t.Run(parameters, func(t *testing.T) {
			t.Parallel()
			result := importFixture(t, owmFixture(1, parameters))
			imported := nodeByName(result.Document, "Weather")
			if imported.Type != n8n.OpenWeatherMapNodeType {
				t.Fatalf("imported as %q, want %q", imported.Type, n8n.OpenWeatherMapNodeType)
			}
			if issues := owmIssues(result); len(issues) != 0 {
				t.Errorf("issues = %#v, want none", issues)
			}
			if len(imported.Parameters) != 1 {
				t.Errorf("parameters = %#v, want the city alone: n8n's defaults are the node's", imported.Parameters)
			}
			if city := imported.Parameters["cityName"]; strings.Contains(parameters, "={{") {
				marker, _ := city.(map[string]any)
				if marker["mode"] != "expression" || marker["value"] != "{{ $json.message.text.split(' ')[1] }}" {
					t.Errorf("cityName = %#v, want an expression marker", city)
				}
			} else if _, isText := city.(string); !isText {
				t.Errorf("cityName = %#v, want the literal text", city)
			}
			if _, bound := imported.Credentials["openWeatherMapApi"]; bound {
				t.Errorf("credentials = %#v, want the n8n reference left unbound", imported.Credentials)
			}

			exported := owmExported(t, result.Document)
			if exported.Type != owmN8NType || exported.TypeVersion != 1 {
				t.Errorf("exported as %s v%v, want %s v1", exported.Type, exported.TypeVersion, owmN8NType)
			}
			if want := decodeParameters(t, parameters); !reflect.DeepEqual(exported.Parameters, want) {
				t.Errorf("exported parameters = %#v, want %#v", exported.Parameters, want)
			}
		})
	}
}

// Every parameter n8n's form has crosses under its own key, an expression in
// any of them stays one, and the round trip gives the same JSON back.
func TestOpenWeatherMapCarriesEveryParameter(t *testing.T) {
	t.Parallel()
	for _, parameters := range []string{
		`{"operation":"5DayForecast","format":"imperial","locationSelection":"coordinates","latitude":"52.52","longitude":"={{ $json.lon }}","language":"de"}`,
		`{"format":"standard","locationSelection":"cityId","cityId":2950159}`,
		`{"locationSelection":"cityId","cityId":"={{ $json.id }}"}`,
		`{"operation":"currentWeather","format":"metric","locationSelection":"zipCode","zipCode":"10115,de","language":"={{ $json.lang }}"}`,
		// A hidden parameter n8n kept after the mode changed is kept too.
		`{"locationSelection":"zipCode","zipCode":"94040,us","cityName":"berlin"}`,
	} {
		t.Run(parameters, func(t *testing.T) {
			t.Parallel()
			result := importFixture(t, owmFixture(1, parameters))
			imported := nodeByName(result.Document, "Weather")
			if issues := owmIssues(result); len(issues) != 0 {
				t.Errorf("issues = %#v, want none", issues)
			}
			want := decodeParameters(t, parameters)
			if len(imported.Parameters) != len(want) {
				t.Errorf("imported parameters = %#v, want each of %#v", imported.Parameters, want)
			}
			for key, value := range want {
				got := imported.Parameters[key]
				if text, isText := value.(string); isText && strings.HasPrefix(text, "=") {
					marker, _ := got.(map[string]any)
					if marker["mode"] != "expression" || marker["value"] != strings.TrimPrefix(text, "=") {
						t.Errorf("%s = %#v, want the expression %s", key, got, text)
					}
					continue
				}
				if !reflect.DeepEqual(got, value) {
					t.Errorf("%s = %#v, want %#v", key, got, value)
				}
			}
			if exported := owmExported(t, result.Document); !reflect.DeepEqual(exported.Parameters, want) {
				t.Errorf("exported parameters = %#v, want %#v", exported.Parameters, want)
			}
		})
	}
}

// Version 1.1 has version 1's parameters and goes back out at 1.1; an empty
// parameter object stays empty both ways.
func TestOpenWeatherMapKeepsTheVersionItCameAt(t *testing.T) {
	t.Parallel()
	result := importFixture(t, owmFixture(1.1, `{"cityName":"lagos,ng","format":"imperial"}`))
	if node := nodeByName(result.Document, "Weather"); node.Type != n8n.OpenWeatherMapNodeType {
		t.Fatalf("version 1.1 imported as %q", node.Type)
	}
	if issues := owmIssues(result); len(issues) != 0 {
		t.Errorf("issues = %#v, want none", issues)
	}
	if exported := owmExported(t, result.Document); exported.TypeVersion != 1.1 {
		t.Errorf("exported typeVersion = %v, want 1.1", exported.TypeVersion)
	}

	empty := importFixture(t, owmFixture(1, `{}`))
	if issues := owmIssues(empty); len(issues) != 0 {
		t.Errorf("issues = %#v, want none from the importer: the missing city is the compiler's to report", issues)
	}
	if exported := owmExported(t, empty.Document); len(exported.Parameters) != 0 || exported.TypeVersion != 1 {
		t.Errorf("exported = %#v v%v, want no parameters at version 1", exported.Parameters, exported.TypeVersion)
	}
}

// What the node cannot run, or does not read, is named with the severity it
// deserves: a selector value it does not have blocks, a parameter it does not
// know is dropped, and an expression for the operation is carried with a note
// on the one way it now differs.
func TestOpenWeatherMapNamesWhatItCannotCarry(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name       string
		parameters string
		field      string
		severity   n8n.IssueSeverity
		reason     string
		carried    bool
	}{
		{"an operation it does not have", `{"operation":"hourlyForecast","cityName":"x"}`, "operation", n8n.SeverityBlocking, "one of currentWeather, 5DayForecast before", true},
		{"a format it does not have", `{"format":"kelvin","cityName":"x"}`, "format", n8n.SeverityBlocking, "one of imperial, metric, standard before", true},
		{"a location mode it does not have", `{"locationSelection":"postcode","cityName":"x"}`, "locationSelection", n8n.SeverityBlocking, "one of cityName, cityId, coordinates, zipCode before", true},
		{"a selector that is not text", `{"format":3,"cityName":"x"}`, "format", n8n.SeverityBlocking, "one of imperial, metric, standard before", true},
		{"a parameter it does not read", `{"cityName":"x","options":{"exclude":"minutely"}}`, "options", n8n.SeverityDropped, "not carried", false},
		{"an expression for the operation", `{"operation":"={{ $json.op }}","cityName":"x"}`, "operation", n8n.SeverityLossy, "first item", true},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			result := importFixture(t, owmFixture(1, test.parameters))
			issues := owmIssues(result)
			if len(issues) != 1 {
				t.Fatalf("issues = %#v, want exactly one", issues)
			}
			issue := issues[0]
			if issue.Field != test.field || issue.Severity != test.severity || !strings.Contains(issue.Reason, test.reason) {
				t.Errorf("issue = %#v, want %s on %s saying %q", issue, test.severity, test.field, test.reason)
			}
			node := nodeByName(result.Document, "Weather")
			if node.Type != n8n.OpenWeatherMapNodeType {
				t.Errorf("imported as %q, want the native node with the issue on it", node.Type)
			}
			if _, present := node.Parameters[test.field]; present != test.carried {
				t.Errorf("%s carried = %v, want %v", test.field, present, test.carried)
			}
		})
	}
}

// The importer takes exactly the selector values the node definition offers:
// each option imports with nothing to fix, and a value that is not an option,
// even one that differs only in case or spacing, blocks. Every parameter the
// definition lists is carried, and nothing else.
func TestOpenWeatherMapImportAcceptsExactlyTheNodesOptions(t *testing.T) {
	t.Parallel()
	definition, found := registry(t).Get(nodes.OpenWeatherMapNodeType, workflow.V(1))
	if !found {
		t.Fatal("the OpenWeatherMap node is not registered")
	}
	byKey := map[string][]string{}
	for _, parameter := range definition.Parameters {
		for _, option := range parameter.Options {
			byKey[parameter.Key] = append(byKey[parameter.Key], option.Value)
		}
	}
	for _, key := range []string{"operation", "format", "locationSelection"} {
		options := byKey[key]
		if len(options) == 0 {
			t.Fatalf("the definition offers no options for %s", key)
		}
		if got := nodes.OpenWeatherMapSelectorValues(key); !reflect.DeepEqual(got, options) {
			t.Errorf("OpenWeatherMapSelectorValues(%s) = %v, want the definition's options %v", key, got, options)
		}
		for _, value := range options {
			encoded, _ := json.Marshal(map[string]any{key: value, "cityName": "x"})
			for _, issue := range owmIssues(importFixture(t, owmFixture(1, string(encoded)))) {
				t.Errorf("%s %q, one of the definition's options, imported with an issue: %#v", key, value, issue)
			}
		}
		for _, value := range []string{"", "unknown", strings.ToUpper(options[0]), " " + options[0]} {
			encoded, _ := json.Marshal(map[string]any{key: value, "cityName": "x"})
			issues := owmIssues(importFixture(t, owmFixture(1, string(encoded))))
			if len(issues) != 1 || issues[0].Field != key || issues[0].Severity != n8n.SeverityBlocking {
				t.Errorf("%s %q, not one of the definition's options, imported with issues %#v, want one blocking issue on it", key, value, issues)
			}
		}
	}

	everything := map[string]any{}
	for _, parameter := range definition.Parameters {
		everything[parameter.Key] = parameter.Default
		if parameter.Default == nil {
			everything[parameter.Key] = "1"
		}
	}
	encoded, _ := json.Marshal(everything)
	result := importFixture(t, owmFixture(1, string(encoded)))
	for _, issue := range owmIssues(result) {
		t.Errorf("a parameter the definition lists imported with an issue: %#v", issue)
	}
	carried := nodeByName(result.Document, "Weather").Parameters
	if len(carried) != len(definition.Parameters) {
		t.Errorf("carried %d parameters (%v), want all %d the definition lists", len(carried), carried, len(definition.Parameters))
	}
}
