package n8n

import (
	"fmt"
	"strings"

	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// OpenWeatherMapNodeType mirrors nodes.OpenWeatherMapNodeType rather than
// importing it, as every other type here does.
// TestOpenWeatherMapImportAgreesWithTheNode keeps the two in step.
const OpenWeatherMapNodeType = "kilasflow.openWeatherMap"

// openWeatherMapPublishedVersions are the typeVersions n8n's OpenWeatherMap
// node has. Their parameters are the same; 1.1 only lets the credential name
// another base URL, which lives in the credential and not in the workflow.
var openWeatherMapPublishedVersions = []float64{1, 1.1}

// openWeatherMapKeys are the parameters the native node reads, by n8n's names.
var openWeatherMapKeys = map[string]bool{
	"operation": true, "format": true, "locationSelection": true,
	"cityName": true, "cityId": true, "latitude": true, "longitude": true, "zipCode": true,
	"language": true,
}

// The values the native node runs for each selector, by n8n's names.
var (
	openWeatherMapOperations = map[string]bool{"currentWeather": true, "5DayForecast": true}
	openWeatherMapFormats    = map[string]bool{"metric": true, "imperial": true, "standard": true}
	openWeatherMapLocations  = map[string]bool{"cityName": true, "cityId": true, "coordinates": true, "zipCode": true}
)

// openWeatherMapToKilas carries n8n's OpenWeatherMap node across.
//
// The native node reads n8n's keys and has n8n's defaults, so a parameter the
// file left out stays out: it means the same thing on both sides, and the
// export writes back exactly what was imported. What the node cannot run, or
// does not read, is named.
func openWeatherMapToKilas(node Node) (map[string]any, []Unsupported) {
	parameters := make(map[string]any, len(node.Parameters))
	issues := make([]Unsupported, 0)
	for _, key := range sortedKeys(node.Parameters) {
		value := node.Parameters[key]
		if !openWeatherMapKeys[key] {
			issues = append(issues, Unsupported{
				Severity: SeverityDropped, Field: key,
				Reason: fmt.Sprintf("n8n's OpenWeatherMap node has no parameter %q that this server knows of, so it was not carried; "+
					"the node reads the operation, format, location and language only", key),
			})
			continue
		}
		parameters[key] = fromN8NValue(value)
	}

	selectors := []struct {
		key, what string
		known     map[string]bool
		runs      string
	}{
		{"operation", "operation", openWeatherMapOperations, "currentWeather or 5DayForecast"},
		{"format", "format", openWeatherMapFormats, "metric, imperial or standard"},
		{"locationSelection", "location selection", openWeatherMapLocations, "cityName, cityId, coordinates or zipCode"},
	}
	for _, selector := range selectors {
		raw, present := node.Parameters[selector.key]
		if !present {
			continue
		}
		text, isText := raw.(string)
		switch {
		case isText && strings.HasPrefix(text, "="):
			if selector.key == "operation" {
				issues = append(issues, Unsupported{
					Severity: SeverityLossy, Field: "operation",
					Reason: "the operation is an expression: n8n worked it out once, from the first item, and ran every item with it; " +
						"this server works it out for each item, which differs only when the items disagree",
				})
			}
		case !isText || !selector.known[text]:
			issues = append(issues, Unsupported{
				Severity: SeverityBlocking, Field: selector.key,
				Reason: fmt.Sprintf("this node's %s is %v, which the OpenWeatherMap node does not run: set it to %s before activating",
					selector.what, raw, selector.runs),
			})
		}
	}
	if len(parameters) == 0 {
		return nil, issues
	}
	return parameters, issues
}

// openWeatherMapToN8N writes the node back under the same keys it came in
// with, restoring the `=` on an expression.
func openWeatherMapToN8N(node workflow.Node) (map[string]any, []Lossy) {
	return packToN8N(node)
}
