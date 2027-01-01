package n8n

import (
	"fmt"
	"strings"

	"github.com/kilaslab/kilas-flow/internal/expression"
	"github.com/kilaslab/kilas-flow/nodes"
)

// n8n's names for the pages of an HTTP Request, and this server's.
var (
	httpPageModes  = [][2]string{{"updateAParameterInEachRequest", nodes.HTTPPagesByParameter}, {"responseContainsNextURL", nodes.HTTPPagesByNextURL}}
	httpPageEnds   = [][2]string{{"responseIsEmpty", nodes.HTTPPagesDoneEmpty}, {"receiveSpecificStatusCodes", nodes.HTTPPagesDoneCodes}, {"other", nodes.HTTPPagesDoneExpression}}
	httpPagePlaces = [][2]string{{"qs", nodes.HTTPPageQuery}, {"headers", nodes.HTTPPageHeader}, {"body", nodes.HTTPPageBody}}
)

// httpPageName translates one of them: from is the side it is given in, 0 for n8n's.
// An empty one is the first, which is n8n's default.
func httpPageName(names [][2]string, from int, value any) (string, bool) {
	text := textOf(constantOrMarker(value))
	if value == nil || value == "" {
		return names[0][1-from], true
	}
	for _, pair := range names {
		if pair[from] == text {
			return pair[1-from], true
		}
	}
	return "", false
}

// httpPagesToKilas carries the pagination option of an HTTP Request.
func httpPagesToKilas(options, parameters map[string]any) []Unsupported {
	const field = "options.pagination"
	wrapper, _ := options["pagination"].(map[string]any)
	pages, _ := wrapper["pagination"].(map[string]any)
	if pages == nil || textOf(pages["paginationMode"]) == nodes.HTTPPagesOff {
		if wrapper == nil && options["pagination"] != nil {
			return []Unsupported{{Severity: SeverityLossy, Field: field, Reason: "these page settings cannot be read, so the node sends one request and returns its answer"}}
		}
		return nil
	}
	refused := func(what string) []Unsupported {
		return []Unsupported{{
			Severity: SeverityBlocking, Field: field,
			Reason: fmt.Sprintf("%s, so the node sends one request and returns its answer. Set \"More pages\" on the node before activating", what),
		}}
	}
	mode, known := httpPageName(httpPageModes, 0, pages["paginationMode"])
	if !known {
		return refused(fmt.Sprintf("the way to the next page %s is not one this server knows", shownText(textOf(pages["paginationMode"]))))
	}
	carried := map[string]any{"pagination": mode}
	if mode == nodes.HTTPPagesByNextURL {
		carried["nextPageUrl"] = fromN8NValue(pages["nextURL"])
	} else {
		collection, _ := pages["parameters"].(map[string]any)
		entries, _ := collection["parameters"].([]any)
		var rows []any
		for _, entry := range entries {
			row, _ := entry.(map[string]any)
			name := constantOrMarker(row["name"])
			if name == nil || name == "" {
				continue
			}
			if expression.IsExpression(name) {
				return refused(fmt.Sprintf("the name of a parameter of each page is the expression %s, and a name here is fixed text", shownText(textOf(row["name"]))))
			}
			place, known := httpPageName(httpPagePlaces, 0, row["type"])
			if !known {
				return refused(fmt.Sprintf("a parameter of each page goes in %s, which is not a place this server knows", shownText(textOf(row["type"]))))
			}
			rows = append(rows, map[string]any{"type": place, "name": textOf(name), "value": fromN8NValue(row["value"])})
		}
		if len(rows) == 0 {
			return []Unsupported{{
				Severity: SeverityLossy, Field: field,
				Reason: "this node asks for more pages and names no parameter that changes, so every request would be the same one; the node sends one request and returns its answer",
			}}
		}
		carried["pageParameters"] = map[string]any{nodes.HTTPPageParameterGroup: rows}
	}
	end, known := httpPageName(httpPageEnds, 0, pages["paginationCompleteWhen"])
	if !known {
		return refused(fmt.Sprintf("the sign of the last page %s is not one this server knows", shownText(textOf(pages["paginationCompleteWhen"]))))
	}
	carried["pagesDoneWhen"] = end
	switch end {
	case nodes.HTTPPagesDoneCodes:
		codes := constantOrMarker(pages["statusCodesWhenComplete"])
		if !expression.IsExpression(codes) {
			codes = textOf(codes)
		}
		carried["pagesDoneStatusCodes"] = codes
	case nodes.HTTPPagesDoneExpression:
		carried["pagesDoneExpression"] = fromN8NValue(pages["completeExpression"])
	}

	var issues []Unsupported
	// Without a limit n8n gets every page there is, and 0 does here.
	carried["maxPages"] = 0.0
	switch limited := constantOrMarker(pages["limitPagesFetched"]); {
	case expression.IsExpression(limited):
		issues = append(issues, Unsupported{
			Severity: SeverityLossy, Field: field + ".pagination.limitPagesFetched",
			Reason: fmt.Sprintf("this node decides with the expression %s whether it stops at a number of pages; here it gets all of them. "+
				"Set \"Maximum pages\" on the node if it should not", shownText(textOf(pages["limitPagesFetched"]))),
		})
	case limited == true || limited == "true":
		carried["maxPages"] = float64(nodes.HTTPDefaultPages)
		if most, set := numberOrExpression(pages["maxRequests"]); set {
			carried["maxPages"] = most
			if number, fixed := most.(float64); fixed && number > nodes.HTTPMaxPages {
				issues = append(issues, Unsupported{
					Severity: SeverityLossy, Field: field + ".pagination.maxRequests",
					Reason: fmt.Sprintf("this node gets up to %v pages, and here it gets %d for each item at most and fails if there are more", number, nodes.HTTPMaxPages),
				})
			}
		}
	}
	if wait, set := numberOrExpression(pages["requestInterval"]); set && wait != 0.0 {
		carried["pageIntervalMs"] = wait
	}
	for _, key := range sortedKeys(pages) {
		switch key {
		case "paginationMode", "nextURL", "parameters", "paginationCompleteWhen", "statusCodesWhenComplete", "completeExpression",
			"limitPagesFetched", "maxRequests", "requestInterval":
		default:
			issues = append(issues, Unsupported{
				Severity: SeverityDropped, Field: field + ".pagination." + key,
				Reason: fmt.Sprintf("the n8n option %q has no KilasFlow equivalent and was not carried", key),
			})
		}
	}
	for key, value := range carried {
		if value != nil {
			parameters[key] = value
		}
	}
	if err := nodes.ValidateHTTPPages(parameters); err != nil {
		issues = append(issues, Unsupported{
			Severity: SeverityBlocking, Field: field,
			Reason: fmt.Sprintf("the page settings of this node came over, and the step refuses them: %v. Change them before activating", err),
		})
	}
	return issues
}

// httpBatchesToKilas carries the batching option of an HTTP Request.
func httpBatchesToKilas(options, parameters map[string]any) {
	wrapper, _ := options["batching"].(map[string]any)
	batch, _ := wrapper["batch"].(map[string]any)
	if batch == nil {
		return
	}
	size, sized := numberOrExpression(batch["batchSize"])
	wait, waits := numberOrExpression(batch["batchInterval"])
	if !sized {
		size = 50.0
	}
	if size == 0.0 {
		size = 1.0
	}
	if number, fixed := size.(float64); fixed && number < 0 || waits && wait == 0.0 {
		// Neither pauses.
		return
	}
	parameters["batchSize"] = size
	if waits {
		parameters["batchIntervalMs"] = wait
	}
}

// httpToolBatches takes them from a tool again, each of whose calls is for one item.
func httpToolBatches(parameters map[string]any) []Unsupported {
	if _, set := parameters["batchSize"]; !set {
		return nil
	}
	delete(parameters, "batchSize")
	delete(parameters, "batchIntervalMs")
	return []Unsupported{{
		Severity: SeverityDropped, Field: "options.batching",
		Reason: "each call of a tool is for one item, so there are no batches to pause between",
	}}
}

// httpPagesToN8N writes the pages and the batches where n8n keeps them.
func httpPagesToN8N(source, options map[string]any) {
	if size := source["batchSize"]; size != nil && size != "" && size != 0.0 {
		batch := map[string]any{"batchSize": toN8NValue(size), "batchInterval": 1000.0}
		if wait := source["batchIntervalMs"]; wait != nil && wait != "" {
			batch["batchInterval"] = toN8NValue(wait)
		}
		options["batching"] = map[string]any{"batch": batch}
	}
	if mode := stringParameter(source, "pagination"); mode == "" || mode == nodes.HTTPPagesOff {
		return
	}
	mode, known := httpPageName(httpPageModes, 1, source["pagination"])
	if !known {
		return
	}
	pages := map[string]any{"paginationMode": mode}
	if mode == httpPageModes[1][0] {
		pages["nextURL"] = toN8NValue(source["nextPageUrl"])
	} else {
		collection, _ := source["pageParameters"].(map[string]any)
		entries, _ := collection[nodes.HTTPPageParameterGroup].([]any)
		rows := make([]any, 0, len(entries))
		for _, entry := range entries {
			row, _ := entry.(map[string]any)
			place, _ := httpPageName(httpPagePlaces, 1, row["type"])
			rows = append(rows, map[string]any{"type": place, "name": toN8NValue(row["name"]), "value": toN8NValue(row["value"])})
		}
		pages["parameters"] = map[string]any{"parameters": rows}
	}
	end, known := httpPageName(httpPageEnds, 1, source["pagesDoneWhen"])
	if !known {
		end = httpPageEnds[0][0]
	}
	pages["paginationCompleteWhen"] = end
	switch end {
	case httpPageEnds[1][0]:
		pages["statusCodesWhenComplete"] = toN8NValue(source["pagesDoneStatusCodes"])
	case httpPageEnds[2][0]:
		pages["completeExpression"] = toN8NValue(source["pagesDoneExpression"])
	}
	switch most := source["maxPages"]; most {
	case 0.0, "0":
		pages["limitPagesFetched"] = false
	case nil, "":
		pages["limitPagesFetched"], pages["maxRequests"] = true, float64(nodes.HTTPDefaultPages)
	default:
		pages["limitPagesFetched"], pages["maxRequests"] = true, toN8NValue(most)
	}
	if wait := source["pageIntervalMs"]; wait != nil && strings.TrimSpace(textOf(toN8NValue(wait))) != "" && wait != 0.0 {
		pages["requestInterval"] = toN8NValue(wait)
	}
	options["pagination"] = map[string]any{"pagination": pages}
}
