package nodes

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/kilaslab/kilas-flow/internal/awaiting"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/safehttp"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// The OpenWeatherMap node reads the current weather, or the five-day forecast
// in three-hour steps, for one place per input item from OpenWeatherMap's
// version 2.5 data API.
//
// Its parameters carry n8n's keys and values, and its defaults are n8n's, so
// an imported node that left a parameter out of the file reads it the way
// n8n would have. The key rides in the appid query parameter, which is the
// only place the API reads it, and the request goes to one fixed address.
const (
	OpenWeatherMapExecutorID = "core.openWeatherMap"
	OpenWeatherMapNodeType   = "kilasflow.openWeatherMap"
	// OpenWeatherMapCredentialType is n8n's own name for the credential, so
	// an imported node asks for the one it was authored against.
	OpenWeatherMapCredentialType = "openWeatherMapApi"
	// openWeatherMapAPIRoot is the only address the node calls. No parameter
	// supplies any part of it except the endpoint picked from a fixed list.
	openWeatherMapAPIRoot = "https://api.openweathermap.org/data/2.5"
)

// The node's selectors and their defaults, n8n's in both cases. The importer
// leaves a parameter n8n omitted out of the document as well, so these are
// what an imported node runs with.
const (
	OpenWeatherMapDefaultOperation = "currentWeather"
	OpenWeatherMapDefaultFormat    = "metric"
	OpenWeatherMapDefaultLocation  = "cityName"
	// OpenWeatherMapDefaultCityID is the city ID n8n's form starts at. It is
	// kept because a node that chose City ID and never changed the number
	// reaches the API with it in n8n, and must here too.
	OpenWeatherMapDefaultCityID = 160001123
)

// The values each selector takes, in the order the editor lists them. They
// are the one table the definition's options, the validator, the executor
// and the n8n importer all read, so none of them can accept a value the
// others refuse.
var (
	openWeatherMapOperationOptions = []node.PropertyOption{
		{Label: "Current weather", Value: "currentWeather"},
		{Label: "5 day forecast", Value: "5DayForecast"},
	}
	openWeatherMapFormatOptions = []node.PropertyOption{
		{Label: "Imperial (°F, miles/hour)", Value: "imperial"},
		{Label: "Metric (°C, metres/second)", Value: "metric"},
		{Label: "Scientific (K, metres/second)", Value: "standard"},
	}
	openWeatherMapLocationOptions = []node.PropertyOption{
		{Label: "City name", Value: "cityName"},
		{Label: "City ID", Value: "cityId"},
		{Label: "Coordinates", Value: "coordinates"},
		{Label: "Zip code", Value: "zipCode"},
	}
)

// openWeatherMapEndpoints maps each operation onto the API path it reads.
// TestOpenWeatherMapEveryOperationHasAnEndpoint keeps it in step with the
// operation options.
var openWeatherMapEndpoints = map[string]string{
	"currentWeather": "weather",
	"5DayForecast":   "forecast",
}

// openWeatherMapSelectorOptions returns the options of one selector by its
// parameter key, or nil for a key that is not a selector.
func openWeatherMapSelectorOptions(key string) []node.PropertyOption {
	switch key {
	case "operation":
		return openWeatherMapOperationOptions
	case "format":
		return openWeatherMapFormatOptions
	case "locationSelection":
		return openWeatherMapLocationOptions
	}
	return nil
}

// OpenWeatherMapSelectorValues returns the values the node runs for one of
// its selectors (operation, format or locationSelection), in the order the
// editor lists them, or nil for any other key. The n8n importer reads it to
// decide which imported selections block activation.
func OpenWeatherMapSelectorValues(key string) []string {
	options := openWeatherMapSelectorOptions(key)
	if options == nil {
		return nil
	}
	values := make([]string, 0, len(options))
	for _, option := range options {
		values = append(values, option.Value)
	}
	return values
}

// OpenWeatherMapParameterKeys returns the keys of every parameter the node
// reads, which are n8n's, in the order the definition lists them.
func OpenWeatherMapParameterKeys() []string {
	parameters := openWeatherMapNode().Parameters
	keys := make([]string, 0, len(parameters))
	for _, parameter := range parameters {
		keys = append(keys, parameter.Key)
	}
	return keys
}

// openWeatherMapRuns reports whether a selector takes a value.
func openWeatherMapRuns(key, value string) bool {
	return slices.Contains(OpenWeatherMapSelectorValues(key), value)
}

// openWeatherMapChoices names a selector's values for a message, as "a, b or
// c".
func openWeatherMapChoices(key string) string {
	values := OpenWeatherMapSelectorValues(key)
	if len(values) < 2 {
		return strings.Join(values, "")
	}
	return strings.Join(values[:len(values)-1], ", ") + " or " + values[len(values)-1]
}

func openWeatherMapNode() node.Definition {
	showFor := func(location string) []node.VisibilityCondition {
		return []node.VisibilityCondition{{Key: "locationSelection", Equals: location}}
	}
	return node.Definition{
		Type:        OpenWeatherMapNodeType,
		Version:     workflow.V(1),
		DisplayName: "OpenWeatherMap",
		Description: "Reads the current weather or the five-day forecast for a place from OpenWeatherMap.",
		Category:    "Core",
		Group:       []node.NodeGroup{node.GroupInput},
		Icon:        &node.NodeIcon{Light: "builtin:cloud-sun"},
		IconColor:   "#eb6e4b",
		Subtitle:    "{{ $parameter.operation }}",
		Inputs:      mainInput(),
		Outputs:     mainOutput(),
		Credentials: []node.CredentialRequirement{{Type: OpenWeatherMapCredentialType, Required: true}},
		Parameters: []node.PropertyDefinition{
			{
				Key: "operation", Label: "Operation", Kind: node.PropertyOptions, Default: OpenWeatherMapDefaultOperation,
				Options:     slices.Clone(openWeatherMapOperationOptions),
				Description: "Current weather is one reading now; 5 day forecast is a list of readings three hours apart.",
			},
			{
				Key: "format", Label: "Format", Kind: node.PropertyOptions, Default: OpenWeatherMapDefaultFormat,
				Options:     slices.Clone(openWeatherMapFormatOptions),
				Description: "The units temperatures and wind speeds come back in.",
			},
			{
				Key: "locationSelection", Label: "Location selection", Kind: node.PropertyOptions, Default: OpenWeatherMapDefaultLocation,
				Options:     slices.Clone(openWeatherMapLocationOptions),
				Description: "How the place is named.",
			},
			{
				Key: "cityName", Label: "City", Kind: node.PropertyString, Required: true, VisibleWhen: showFor("cityName"),
				Description: "A city name, optionally followed by a comma and a two-letter country code, such as berlin,de.",
			},
			{
				Key: "cityId", Label: "City ID", Kind: node.PropertyNumber, Required: true, VisibleWhen: showFor("cityId"),
				Default:     OpenWeatherMapDefaultCityID,
				Description: "OpenWeatherMap's numeric ID for the city, from the city list it publishes.",
			},
			{
				Key: "latitude", Label: "Latitude", Kind: node.PropertyString, Required: true, VisibleWhen: showFor("coordinates"),
				Description: "Decimal degrees, from -90 to 90, such as 52.52.",
			},
			{
				Key: "longitude", Label: "Longitude", Kind: node.PropertyString, Required: true, VisibleWhen: showFor("coordinates"),
				Description: "Decimal degrees, from -180 to 180, such as 13.39.",
			},
			{
				Key: "zipCode", Label: "Zip code", Kind: node.PropertyString, Required: true, VisibleWhen: showFor("zipCode"),
				Description: "A postal code, followed by a comma and a two-letter country code, such as 10115,de; without one the API assumes the United States.",
			},
			{
				Key: "language", Label: "Language", Kind: node.PropertyString,
				Description: "A language code for the weather descriptions, such as en, de or id. Empty leaves the API's own, English.",
			},
		},
		SharedSettings: sharedSettings(),
		ExecutorID:     OpenWeatherMapExecutorID,
		Validate:       validateOpenWeatherMap,
	}
}

// openWeatherMapSelection reads the three selectors with n8n's defaults for a
// parameter that was left out.
func openWeatherMapSelection(parameters map[string]any) (operation, format, location string) {
	operation = strings.TrimSpace(textValue(parameters["operation"], OpenWeatherMapDefaultOperation))
	format = strings.TrimSpace(textValue(parameters["format"], OpenWeatherMapDefaultFormat))
	location = strings.TrimSpace(textValue(parameters["locationSelection"], OpenWeatherMapDefaultLocation))
	return operation, format, location
}

// validateOpenWeatherMap refuses a literal selector the node does not run.
// A selector that is an expression is judged per item when the node runs,
// and so is one written as a plain string holding `{{`: the run resolves such
// a string as an expression (templateStringsAsExpressions), so it is not the
// value it spells.
func validateOpenWeatherMap(n workflow.Node) error {
	for _, selector := range []struct{ key, what, does string }{
		{"operation", "operation", "it reads"},
		{"format", "format", "it returns units in"},
		{"locationSelection", "location selection", "it takes"},
	} {
		raw, present := n.Parameters[selector.key]
		if !present || raw == nil {
			continue
		}
		text, literal := raw.(string)
		if !literal || strings.Contains(text, "{{") {
			continue
		}
		value := strings.TrimSpace(text)
		if value == "" {
			continue
		}
		if !openWeatherMapRuns(selector.key, value) {
			return fmt.Errorf("the OpenWeatherMap node has no %s %q; %s %s", selector.what, value, selector.does, openWeatherMapChoices(selector.key))
		}
	}
	return nil
}

// OpenWeatherMapExecutor runs the OpenWeatherMap node.
type OpenWeatherMapExecutor struct {
	// root is the API address requests go to, with no trailing slash.
	root   string
	policy safehttp.Policy
	client *http.Client
}

// NewOpenWeatherMapExecutor builds the node over the egress policy.
func NewOpenWeatherMapExecutor(policy safehttp.Policy) *OpenWeatherMapExecutor {
	return &OpenWeatherMapExecutor{root: openWeatherMapAPIRoot, policy: policy, client: safehttp.NewClient(policy)}
}

// Execute reads the weather once per item, with that item's parameters
// resolved, and emits the API's answer as the item. A failure fails the
// item it belongs to; the runner keeps the others when the node continues on
// failure.
func (executor *OpenWeatherMapExecutor) Execute(ctx context.Context, ir workflow.IRNode, input workflow.NodeInput, request engine.Request) (workflow.NodeOutput, error) {
	return chatItems(ctx, ir, input, request, func(resolved workflow.IRNode, item workflow.Item) ([]workflow.Item, error) {
		query, endpoint, err := openWeatherMapQuery(resolved)
		if err != nil {
			return nil, fmt.Errorf("node %q: %w", resolved.Name, err)
		}
		answer, err := executor.read(ctx, resolved, request, endpoint, query)
		if err != nil {
			return nil, err
		}
		return []workflow.Item{{JSON: answer, Paired: item.Paired}}, nil
	})
}

// openWeatherMapQuery builds the endpoint and query string for one item's
// resolved parameters, refusing a place that is empty, a value that is a list
// or an object, or a selector the node does not run before anything is sent.
func openWeatherMapQuery(ir workflow.IRNode) (url.Values, string, error) {
	operation, format, location := openWeatherMapSelection(ir.Parameters)
	endpoint, known := openWeatherMapEndpoints[operation]
	if !known || !openWeatherMapRuns("operation", operation) {
		return nil, "", fmt.Errorf("the operation %q is not one this node runs: use %s", operation, openWeatherMapChoices("operation"))
	}
	if !openWeatherMapRuns("format", format) {
		return nil, "", fmt.Errorf("the format %q is not one the API accepts: use %s", format, openWeatherMapChoices("format"))
	}
	if err := openWeatherMapScalar(ir.Parameters, "language", "language"); err != nil {
		return nil, "", err
	}
	query := url.Values{}
	query.Set("units", format)
	switch location {
	case "cityName":
		if err := openWeatherMapScalar(ir.Parameters, "cityName", "city name"); err != nil {
			return nil, "", err
		}
		city := strings.TrimSpace(textValue(ir.Parameters["cityName"], ""))
		if city == "" {
			return nil, "", fmt.Errorf("the city name is empty")
		}
		query.Set("q", city)
	case "cityId":
		if err := openWeatherMapScalar(ir.Parameters, "cityId", "city ID"); err != nil {
			return nil, "", err
		}
		id, err := openWeatherMapCityID(ir.Parameters)
		if err != nil {
			return nil, "", err
		}
		query.Set("id", id)
	case "coordinates":
		for _, key := range []string{"latitude", "longitude"} {
			if err := openWeatherMapScalar(ir.Parameters, key, key); err != nil {
				return nil, "", err
			}
		}
		latitude, err := openWeatherMapCoordinate(ir.Parameters["latitude"], "latitude", 90)
		if err != nil {
			return nil, "", err
		}
		longitude, err := openWeatherMapCoordinate(ir.Parameters["longitude"], "longitude", 180)
		if err != nil {
			return nil, "", err
		}
		query.Set("lat", latitude)
		query.Set("lon", longitude)
	case "zipCode":
		if err := openWeatherMapScalar(ir.Parameters, "zipCode", "zip code"); err != nil {
			return nil, "", err
		}
		zip := strings.TrimSpace(textValue(ir.Parameters["zipCode"], ""))
		if zip == "" {
			return nil, "", fmt.Errorf("the zip code is empty")
		}
		query.Set("zip", zip)
	default:
		return nil, "", fmt.Errorf("the location selection %q is not one this node knows: use %s", location, openWeatherMapChoices("locationSelection"))
	}
	if language := strings.TrimSpace(textValue(ir.Parameters["language"], "")); language != "" {
		query.Set("lang", language)
	}
	return query, endpoint, nil
}

// openWeatherMapScalar refuses a place or language that resolved to a list or
// an object. textValue would write one out as JSON, so an expression that
// picked a whole field (["berlin","de"]) would otherwise reach the API as
// that text rather than as the single value the author meant.
func openWeatherMapScalar(parameters map[string]any, key, name string) error {
	switch parameters[key].(type) {
	case nil, string, bool, float64, float32, int, int64, json.Number:
		return nil
	case []any:
		return fmt.Errorf("the %s is a list, not a single value: pick one element in the expression", name)
	case map[string]any:
		return fmt.Errorf("the %s is an object, not a single value: pick one field in the expression", name)
	default:
		return fmt.Errorf("the %s is not a single value", name)
	}
}

// openWeatherMapCityID reads the city ID as the whole number the API expects,
// from a number or from the text an expression produced. Absent is n8n's
// default; anything that is not a positive whole number is refused rather
// than sent as something the author did not write.
func openWeatherMapCityID(parameters map[string]any) (string, error) {
	raw, present := parameters["cityId"]
	if !present || raw == nil {
		return strconv.Itoa(OpenWeatherMapDefaultCityID), nil
	}
	var value float64
	switch typed := raw.(type) {
	case float64:
		value = typed
	case int:
		value = float64(typed)
	case int64:
		value = float64(typed)
	case json.Number:
		parsed, err := typed.Float64()
		if err != nil {
			return "", fmt.Errorf("the city ID %q is not a number", typed.String())
		}
		value = parsed
	case string:
		text := strings.TrimSpace(typed)
		if text == "" {
			return "", fmt.Errorf("the city ID is empty")
		}
		parsed, err := strconv.ParseFloat(text, 64)
		if err != nil {
			return "", fmt.Errorf("the city ID %q is not a number", text)
		}
		value = parsed
	default:
		return "", fmt.Errorf("the city ID is not a number")
	}
	if value <= 0 || value != math.Trunc(value) || value > 1e15 {
		return "", fmt.Errorf("the city ID %s is not a positive whole number", strconv.FormatFloat(value, 'f', -1, 64))
	}
	return strconv.FormatFloat(value, 'f', 0, 64), nil
}

// openWeatherMapCoordinate reads a latitude or longitude, from text or from a
// number an expression produced, and refuses one that is empty, not a number
// or out of range.
func openWeatherMapCoordinate(raw any, name string, limit float64) (string, error) {
	text := strings.TrimSpace(textValue(raw, ""))
	if text == "" {
		return "", fmt.Errorf("the %s is empty", name)
	}
	value, err := strconv.ParseFloat(text, 64)
	if err != nil || math.IsNaN(value) || math.IsInf(value, 0) {
		return "", fmt.Errorf("the %s %q is not a number", name, text)
	}
	if value < -limit || value > limit {
		return "", fmt.Errorf("the %s %s is outside -%v to %v", name, text, limit, limit)
	}
	return strconv.FormatFloat(value, 'f', -1, 64), nil
}

// read sends one request under the node's credential and returns the answer.
//
// The key is in the URL, so a transport error has its URL redacted, and the
// run scrubs every resolved secret from whatever error is left. The API's
// own explanation of a refusal is quoted, scrubbed and cut short; it names
// the problem ("city not found", "Invalid API key") and never the key.
func (executor *OpenWeatherMapExecutor) read(ctx context.Context, ir workflow.IRNode, request engine.Request, endpoint string, query url.Values) (map[string]any, error) {
	target, err := url.Parse(executor.root + "/" + endpoint)
	if err != nil {
		return nil, fmt.Errorf("node %q: the OpenWeatherMap address could not be built", ir.Name)
	}
	target.RawQuery = query.Encode()
	if err := executor.policy.CheckURL(target); err != nil {
		return nil, fmt.Errorf("node %q: %w", ir.Name, safehttp.RedactError(err))
	}
	httpRequest, err := http.NewRequestWithContext(ctx, http.MethodGet, target.String(), nil)
	if err != nil {
		return nil, fmt.Errorf("node %q: the OpenWeatherMap request could not be built", ir.Name)
	}
	httpRequest.Header.Set("Accept", "application/json")
	if err := request.AuthenticateAs(ctx, ir, OpenWeatherMapCredentialType, httpRequest); err != nil {
		return nil, err
	}
	// The key as the credential placed it, so this node can take it out of
	// anything it reports even where the run's own scrubbing is not wired.
	key := httpRequest.URL.Query().Get("appid")
	response, err := awaiting.Do(executor.client, httpRequest)
	if err != nil {
		return nil, fmt.Errorf("node %q: OpenWeatherMap could not be reached: %s", ir.Name, withoutKey(safehttp.RedactError(err).Error(), key))
	}
	contents, truncated, err := executor.policy.ReadResponse(response)
	_ = response.Body.Close()
	if err != nil {
		return nil, fmt.Errorf("node %q: read the OpenWeatherMap answer: %w", ir.Name, err)
	}
	if truncated {
		return nil, fmt.Errorf("node %q: the OpenWeatherMap answer exceeds the configured size limit", ir.Name)
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return nil, openWeatherMapStatusError(ir, request, endpoint, key, response, contents)
	}
	var answer map[string]any
	if err := json.Unmarshal(contents, &answer); err != nil || answer == nil {
		return nil, fmt.Errorf("node %q: OpenWeatherMap answered %d with something other than a JSON object", ir.Name, response.StatusCode)
	}
	return answer, nil
}

// openWeatherMapStatusError describes a refused read by its status and the
// API's own message, which OpenWeatherMap puts in a JSON message field.
func openWeatherMapStatusError(ir workflow.IRNode, request engine.Request, endpoint, key string, response *http.Response, contents []byte) error {
	detail := ""
	var refusal map[string]any
	if json.Unmarshal(contents, &refusal) == nil {
		detail = strings.TrimSpace(textValue(refusal["message"], ""))
	} else {
		detail = strings.TrimSpace(string(contents))
	}
	// Scrubbed before the cut, so a cut through the key cannot leave a piece
	// of it that no longer matches.
	detail = strings.TrimSpace(withoutKey(request.Scrub(detail), key))
	if len(detail) > 300 {
		detail = truncateUTF8(detail, 300) + "…"
	}
	action := "the current weather"
	if endpoint == "forecast" {
		action = "the 5 day forecast"
	}
	var hint string
	switch response.StatusCode {
	case http.StatusUnauthorized:
		hint = "; check the API key in the OpenWeatherMap credential (a new key can take a while to start working)"
	case http.StatusTooManyRequests:
		hint = "; this key has used up its calls for now"
	}
	if detail == "" {
		return fmt.Errorf("node %q: OpenWeatherMap answered %d to a read of %s%s", ir.Name, response.StatusCode, action, hint)
	}
	return fmt.Errorf("node %q: OpenWeatherMap answered %d to a read of %s: %s%s", ir.Name, response.StatusCode, action, detail, hint)
}

// withoutKey takes the API key out of a message.
func withoutKey(text, key string) string {
	if strings.TrimSpace(key) == "" {
		return text
	}
	return strings.ReplaceAll(text, key, "[redacted]")
}
