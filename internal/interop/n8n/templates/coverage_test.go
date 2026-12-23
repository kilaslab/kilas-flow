package templates

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/credentials"
	"github.com/kilaslab/kilas-flow/internal/interop/n8n"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/shippedcatalogue"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

var updateBaseline = flag.Bool("update-baseline", false, "rewrite COVERAGE.md and coverage.json from this run")

// syncCommand materialises the corpus. A test that skips names it.
const syncCommand = "scripts/template-corpus-sync.sh (or make templates)"

// dirEnv overrides where the fetched fixtures are read from.
const dirEnv = "KILASFLOW_TEMPLATE_CORPUS_DIR"

// graphBlocker names a blocking issue that belongs to no single node type: a
// cycle n8n allows and KilasFlow refuses, or a refusal of the graph's shape.
const graphBlocker = "(workflow graph)"

// greedySteps is how much of the greedy unlock order the report keeps.
const greedySteps = 30

func fixtureDir() string {
	if override := strings.TrimSpace(os.Getenv(dirEnv)); override != "" {
		return override
	}
	return "fixtures"
}

// fixture is one template as the sync script keeps it.
type fixture struct {
	Template int          `json:"template"`
	Nodes    []sourceNode `json:"nodes"`
	payload  []byte
}

// sourceNode is the part of a template's node the report reads: enough to
// attribute a blocking issue and describe its shape. It is decoded loosely on
// purpose. Templates on n8n.io are not all well formed (a credentials entry
// written as a string, a version as text), and the importer is the authority
// on what it accepts: a malformed template has to reach it and be scored as
// refused, not stop the measurement.
type sourceNode struct {
	Name        string
	Type        string
	TypeVersion string
	Parameters  map[string]any
	// Credentials are the n8n credential type names the node referenced,
	// sorted. The references themselves belong to the author's instance.
	Credentials []string
}

func (current *sourceNode) UnmarshalJSON(payload []byte) error {
	var raw map[string]any
	if err := json.Unmarshal(payload, &raw); err != nil {
		return nil // not an object: nothing to describe, the importer decides
	}
	current.Name, _ = raw["name"].(string)
	current.Type, _ = raw["type"].(string)
	switch version := raw["typeVersion"].(type) {
	case float64:
		current.TypeVersion = strconv.FormatFloat(version, 'f', -1, 64)
	case string:
		current.TypeVersion = version
	}
	current.Parameters, _ = raw["parameters"].(map[string]any)
	if references, ok := raw["credentials"].(map[string]any); ok {
		for credentialType := range references {
			current.Credentials = append(current.Credentials, credentialType)
		}
		sort.Strings(current.Credentials)
	}
	return nil
}

// templateScore is one template's result. Nothing in it is the author's: the
// template is named by id and its blockers by n8n type.
type templateScore struct {
	Template int  `json:"template"`
	Nodes    int  `json:"nodes"`
	Imported bool `json:"imported"`
	// Ready means the only blocking issues left are credentials to attach,
	// each of a type KilasFlow has and the imported node accepts. That is the
	// state every template import ends in, n8n's own included: a template
	// never carries its author's credentials.
	Ready bool `json:"ready"`
	// Clean means no blocking issue at all, credentials included. It is
	// stricter than Ready and only true of templates that need no account.
	Clean bool `json:"clean"`
	// Attach lists the credential types left to attach on a ready template.
	Attach []string `json:"attach,omitempty"`
	// Blockers are the node types with a gap: anything blocking but an
	// attachable credential.
	Blockers []string `json:"blockers,omitempty"`
	// why holds what blocked each node, for the message a regression prints.
	// It is not pinned in coverage.json.
	why []string
	// Refusal is the importer's own sentence when it refused the file.
	Refusal string `json:"refusal,omitempty"`
}

// blocker is one n8n node type that keeps templates from importing clean,
// with the shape of its instances: the versions, the operations and the
// parameter names gap work has to cover. All three are n8n's schema.
type blocker struct {
	Type      string `json:"type"`
	Templates int    `json:"templates"`
	// Only counts templates this type is the sole blocker of: what adding
	// it alone would turn clean.
	Only          int            `json:"only"`
	Instances     int            `json:"instances"`
	Versions      map[string]int `json:"versions,omitempty"`
	Operations    map[string]int `json:"operations,omitempty"`
	ParameterKeys map[string]int `json:"parameterKeys,omitempty"`
	// Reasons counts what about the node blocked: the field the importer
	// named, "node type" for a type it has no mapping for, or "credential"
	// and the n8n credential type a mapped node cannot take.
	Reasons map[string]int `json:"reasons,omitempty"`
}

// greedyStep is one pick of the greedy unlock order: the type that turns the
// most templates clean given the ones already picked.
type greedyStep struct {
	Type    string `json:"type"`
	Unlocks int    `json:"unlocks"`
	Ready   int    `json:"readyAfter"`
}

type coverage struct {
	Comment   string          `json:"comment"`
	RankedAt  string          `json:"rankedAt"`
	Total     int             `json:"total"`
	Imported  int             `json:"imported"`
	Ready     int             `json:"ready"`
	Clean     int             `json:"clean"`
	Greedy    []greedyStep    `json:"greedy"`
	Blockers  []blocker       `json:"blockers"`
	Templates []templateScore `json:"templates"`
}

type manifest struct {
	Source struct {
		RankedAt string `json:"rankedAt"`
		Ranked   int    `json:"ranked"`
	} `json:"source"`
	Templates []struct {
		Template int    `json:"template"`
		SHA256   string `json:"sha256"`
	} `json:"templates"`
}

func loadManifest(t *testing.T) manifest {
	t.Helper()
	payload, err := os.ReadFile("MANIFEST.json")
	if err != nil {
		t.Fatalf("read MANIFEST.json: %v", err)
	}
	var pins manifest
	if err := json.Unmarshal(payload, &pins); err != nil {
		t.Fatalf("parse MANIFEST.json: %v", err)
	}
	return pins
}

// loadFixtures reads the fixtures verified.json vouches for. A fixture the
// sync dropped as drifted is not there to read; one it did not verify is
// skipped, so nothing unpinned is ever scored.
func loadFixtures(t *testing.T) []fixture {
	t.Helper()
	dir := fixtureDir()
	var verified struct {
		Verified []int `json:"verified"`
	}
	payload, err := os.ReadFile(filepath.Join(dir, "verified.json"))
	if err != nil {
		t.Fatalf("read verified.json: %v (run %s)", err, syncCommand)
	}
	if err := json.Unmarshal(payload, &verified); err != nil {
		t.Fatalf("parse verified.json: %v", err)
	}
	fixtures := make([]fixture, 0, len(verified.Verified))
	for _, id := range verified.Verified {
		payload, err := os.ReadFile(filepath.Join(dir, strconv.Itoa(id)+".json"))
		if err != nil {
			t.Fatalf("read template %d: %v", id, err)
		}
		// A file that does not decode is still scored: the importer refuses
		// it and the report says so.
		var current fixture
		_ = json.Unmarshal(payload, &current)
		current.Template = id
		current.payload = payload
		fixtures = append(fixtures, current)
	}
	sort.Slice(fixtures, func(i, j int) bool { return fixtures[i].Template < fixtures[j].Template })
	return fixtures
}

func available() bool {
	_, err := os.Stat(filepath.Join(fixtureDir(), "verified.json"))
	return err == nil
}

func shippedCatalog(t *testing.T) workflow.Catalog {
	t.Helper()
	registry := node.NewRegistry()
	if err := shippedcatalogue.Register(registry); err != nil {
		t.Fatalf("shippedcatalogue.Register() error = %v", err)
	}
	return registry
}

// blockerType names the n8n type a blocking issue is about. A Python Code
// node and a JavaScript one the runtime refuses are different gaps, so the
// language is part of the name.
func blockerType(issue n8n.ImportIssue, source map[string]sourceNode) string {
	nodeType := issue.Type
	original, found := source[issue.NodeName]
	if nodeType == "" && found {
		nodeType = original.Type
	}
	if nodeType == "" {
		return graphBlocker
	}
	if nodeType == "n8n-nodes-base.code" && found {
		if language, _ := original.Parameters["language"].(string); language == "python" || language == "pythonNative" {
			return nodeType + " (Python)"
		}
	}
	return nodeType
}

// operationOf is the resource and operation a node instance is configured
// for, or its mode where it has those instead. They are option values from
// the node's schema, never free text.
func operationOf(source sourceNode) string {
	parts := []string{}
	for _, key := range []string{"resource", "operation", "mode"} {
		if value, ok := source.Parameters[key].(string); ok && value != "" && !strings.HasPrefix(value, "=") && len(value) <= 48 {
			parts = append(parts, key+"="+value)
		}
	}
	if len(parts) == 0 {
		return "(default)"
	}
	return strings.Join(parts, " ")
}

func measure(fixtures []fixture, catalog workflow.Catalog) coverage {
	result := coverage{Total: len(fixtures)}
	byType := map[string]*blocker{}
	for _, current := range fixtures {
		score := templateScore{Template: current.Template, Nodes: len(current.Nodes)}
		source := map[string]sourceNode{}
		for _, sourceNode := range current.Nodes {
			source[sourceNode.Name] = sourceNode
		}
		imported, err := n8n.Import(current.payload, catalog)
		if err != nil {
			score.Refusal = oneLine(err.Error())
			result.Templates = append(result.Templates, score)
			continue
		}
		score.Imported = true
		result.Imported++
		converted := map[string]workflow.Node{}
		for _, importedNode := range imported.Document.Nodes {
			converted[importedNode.Name] = importedNode
		}
		types := map[string]bool{}
		attach := map[string]bool{}
		blocking := 0
		for _, issue := range imported.Unsupported {
			if issue.Severity != n8n.SeverityBlocking {
				continue
			}
			blocking++
			original, found := source[issue.NodeName]
			reason := reasonOf(issue)
			if issue.Field == "credentials" && found {
				inUse := credentialsInUse(original)
				missing := unattachable(inUse, converted[issue.NodeName], catalog)
				if len(missing) == 0 {
					for _, credentialType := range inUse {
						attach[credentialType] = true
					}
					continue
				}
				reason = "credential " + strings.Join(missing, ", ")
			}
			name := blockerType(issue, source)
			entry := byType[name]
			if entry == nil {
				entry = &blocker{Type: name, Versions: map[string]int{}, Operations: map[string]int{}, ParameterKeys: map[string]int{}, Reasons: map[string]int{}}
				byType[name] = entry
			}
			entry.Instances++
			entry.Reasons[reason]++
			score.why = append(score.why, fmt.Sprintf("%s: %s, %.160s", issue.NodeName, reason, issue.Reason))
			if found && name != graphBlocker {
				entry.Versions[original.TypeVersion]++
				entry.Operations[operationOf(original)]++
				for key := range original.Parameters {
					entry.ParameterKeys[key]++
				}
			}
			types[name] = true
		}
		for name := range types {
			score.Blockers = append(score.Blockers, name)
			byType[name].Templates++
			if len(types) == 1 {
				byType[name].Only++
			}
		}
		sort.Strings(score.Blockers)
		score.Ready = len(score.Blockers) == 0
		score.Clean = blocking == 0
		if score.Ready {
			result.Ready++
			for credentialType := range attach {
				score.Attach = append(score.Attach, credentialType)
			}
			sort.Strings(score.Attach)
		}
		if score.Clean {
			result.Clean++
		}
		result.Templates = append(result.Templates, score)
	}
	for _, entry := range byType {
		result.Blockers = append(result.Blockers, *entry)
	}
	sort.Slice(result.Blockers, func(i, j int) bool {
		left, right := result.Blockers[i], result.Blockers[j]
		if left.Templates != right.Templates {
			return left.Templates > right.Templates
		}
		return left.Type < right.Type
	})
	result.Greedy = greedy(result.Templates, result.Ready)
	return result
}

// reasonOf names what a blocking issue is about: the field the importer
// pointed at, or the node type itself when it pointed at nothing narrower.
func reasonOf(issue n8n.ImportIssue) string {
	if issue.Field == "" {
		return "node type"
	}
	return issue.Field
}

// credentialsInUse is the credential types a source node lists that its
// parameters use, as the importer reads them (n8n.CredentialsInUse): n8n
// keeps a stale entry after an authentication change, and the imported
// workflow needs only the ones the node reads, so only those are scored.
func credentialsInUse(original sourceNode) []string {
	version, _ := strconv.ParseFloat(original.TypeVersion, 64)
	return n8n.CredentialsInUse(original.Type, version, original.Parameters, original.Credentials)
}

// unattachable returns the n8n credential types a node referenced that it
// cannot take here: a type KilasFlow has no definition for, or one the
// imported node neither declares nor admits by its parameters, under its own
// name or under a local equivalent the importer names
// (n8n.LocalCredentialTypes). An empty result means the user only has to
// attach a credential, which is what any template import asks of them.
func unattachable(referenced []string, imported workflow.Node, catalog workflow.Catalog) []string {
	if imported.Type == "" {
		return referenced
	}
	definition, found := catalog.Lookup(imported.Type, imported.TypeVersion)
	if !found {
		return referenced
	}
	declared := map[string]bool{}
	for _, credentialType := range definition.CredentialTypes {
		declared[credentialType] = true
	}
	for _, credentialType := range definition.RequiredCredentials {
		declared[credentialType] = true
	}
	var missing []string
	for _, credentialType := range referenced {
		attachable := false
		for _, local := range n8n.LocalCredentialTypes(credentialType, imported.Type) {
			if _, known := credentials.Default().Get(local); !known {
				continue
			}
			// A node that admits a type by its parameters (the HTTP Request's
			// predefined mode) takes it in the compiler too, so the score asks
			// the node the same way.
			if declared[local] || (definition.AcceptsCredential != nil && definition.AcceptsCredential(imported.Parameters, local)) {
				attachable = true
				break
			}
		}
		if !attachable {
			missing = append(missing, credentialType)
		}
	}
	return missing
}

// greedy picks, step by step, the blocker whose addition turns the most
// remaining templates ready. Ties go to the type touching more templates, so
// an early pick also shortens other templates' lists.
func greedy(scores []templateScore, ready int) []greedyStep {
	remaining := map[int]map[string]bool{}
	touches := map[string]int{}
	for _, score := range scores {
		if !score.Imported || score.Ready {
			continue
		}
		set := map[string]bool{}
		for _, name := range score.Blockers {
			set[name] = true
			touches[name]++
		}
		remaining[score.Template] = set
	}
	var steps []greedyStep
	for len(steps) < greedySteps && len(remaining) > 0 {
		unlocks := map[string]int{}
		for _, set := range remaining {
			if len(set) == 1 {
				for name := range set {
					unlocks[name]++
				}
			}
		}
		best, bestUnlocks := "", 0
		for name, count := range touches {
			if count == 0 {
				continue
			}
			if unlocks[name] > bestUnlocks || (unlocks[name] == bestUnlocks && (best == "" || touches[name] > touches[best] || (touches[name] == touches[best] && name < best))) {
				best, bestUnlocks = name, unlocks[name]
			}
		}
		if best == "" {
			break
		}
		for template, set := range remaining {
			if set[best] {
				delete(set, best)
				touches[best]--
				if len(set) == 0 {
					delete(remaining, template)
				}
			}
		}
		delete(touches, best)
		ready += bestUnlocks
		steps = append(steps, greedyStep{Type: best, Unlocks: bestUnlocks, Ready: ready})
	}
	return steps
}

func oneLine(text string) string {
	text = strings.TrimSpace(text)
	if index := strings.IndexByte(text, '\n'); index >= 0 {
		text = text[:index]
	}
	if len(text) > 160 {
		text = text[:157] + "…"
	}
	return text
}

func TestTemplateCoverage(t *testing.T) {
	if !available() {
		t.Skipf("no template corpus materialised; fetch it with: %s", syncCommand)
	}
	pins := loadManifest(t)
	fixtures := loadFixtures(t)
	measured := measure(fixtures, shippedCatalog(t))
	measured.RankedAt = pins.Source.RankedAt
	measured.Comment = "n8n template coverage (FEAT-274c4p). ready = n8n.Import reported no blocking issue but credentials to attach that KilasFlow and the node accept; clean = no blocking issue at all. Regenerate with make templates-baseline, and say in the commit which templates moved and why."

	summary := fmt.Sprintf("n8n template coverage: %d of %d templates import ready to run once credentials are attached (%.1f%%), %d need nothing at all", measured.Ready, measured.Total, percent(measured.Ready, measured.Total), measured.Clean)
	t.Log(summary)
	annotate("notice", summary)
	var top []string
	for _, step := range measured.Greedy[:min(5, len(measured.Greedy))] {
		top = append(top, fmt.Sprintf("%s +%d", step.Type, step.Unlocks))
	}
	annotate("notice", "next unlocks: "+strings.Join(top, ", "))

	if *updateBaseline {
		writeJSON(t, "coverage.json", measured)
		if err := os.WriteFile("COVERAGE.md", []byte(renderMarkdown(measured)), 0o644); err != nil {
			t.Fatalf("write COVERAGE.md: %v", err)
		}
		return
	}
	compare(t, measured)
}

// annotate prints a GitHub Actions workflow command when running on a runner,
// so the score shows on the check without anyone opening the log.
func annotate(level, message string) {
	if os.Getenv("GITHUB_ACTIONS") == "true" {
		fmt.Printf("::%s title=Template coverage::%s\n", level, message)
	}
}

func writeJSON(t *testing.T, path string, value any) {
	t.Helper()
	payload, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		t.Fatalf("encode %s: %v", path, err)
	}
	if err := os.WriteFile(path, append(payload, '\n'), 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

// compare holds the measurement to the committed baseline. A template that
// was ready (or clean) and is not any more fails; a gain passes and asks for
// the baseline to be regenerated, so the next change is held to it.
func compare(t *testing.T, measured coverage) {
	t.Helper()
	payload, err := os.ReadFile("coverage.json")
	if os.IsNotExist(err) {
		t.Logf("no coverage.json yet; create it with make templates-baseline")
		return
	}
	if err != nil {
		t.Fatalf("read coverage.json: %v", err)
	}
	var committed coverage
	if err := json.Unmarshal(payload, &committed); err != nil {
		t.Fatalf("parse coverage.json: %v", err)
	}
	regressed, gained := regressions(committed, measured)
	if len(gained) > 0 {
		message := fmt.Sprintf("%d more templates import ready than the baseline (%s); regenerate it with make templates-baseline", len(gained), strings.Join(gained, ", "))
		t.Log(message)
		annotate("notice", message)
	}
	if len(regressed) > 0 {
		t.Errorf("templates that imported ready in coverage.json no longer do:\n  %s", strings.Join(regressed, "\n  "))
	}
}

// regressions compares two measurements template by template. A template the
// newer one did not measure (drifted upstream, dropped by a lenient sync) is
// neither a regression nor a gain.
func regressions(committed, measured coverage) (regressed, gained []string) {
	now := map[int]templateScore{}
	for _, score := range measured.Templates {
		now[score.Template] = score
	}
	before := map[int]bool{}
	for _, score := range committed.Templates {
		before[score.Template] = score.Ready
		current, measuredNow := now[score.Template]
		if !measuredNow {
			continue
		}
		switch {
		case score.Ready && !current.Ready:
			regressed = append(regressed, fmt.Sprintf("template %d is now blocked by %s", score.Template, describeBlockers(current)))
		case score.Clean && !current.Clean:
			regressed = append(regressed, fmt.Sprintf("template %d needed no credential and now asks for %s", score.Template, strings.Join(current.Attach, ", ")))
		}
	}
	for _, score := range measured.Templates {
		if score.Ready && !before[score.Template] {
			gained = append(gained, strconv.Itoa(score.Template))
		}
	}
	return regressed, gained
}

func describeBlockers(score templateScore) string {
	if !score.Imported {
		return "an import refusal: " + score.Refusal
	}
	described := strings.Join(score.Blockers, ", ")
	if len(score.why) > 0 {
		sort.Strings(score.why)
		described += " (" + strings.Join(score.why, "; ") + ")"
	}
	return described
}

func percent(count, total int) float64 {
	if total == 0 {
		return 0
	}
	return float64(count) * 100 / float64(total)
}

func topEntries(counts map[string]int, limit int) string {
	type pair struct {
		key   string
		count int
	}
	pairs := make([]pair, 0, len(counts))
	for key, count := range counts {
		pairs = append(pairs, pair{key, count})
	}
	sort.Slice(pairs, func(i, j int) bool {
		if pairs[i].count != pairs[j].count {
			return pairs[i].count > pairs[j].count
		}
		return pairs[i].key < pairs[j].key
	})
	parts := []string{}
	for index, entry := range pairs {
		if index == limit {
			parts = append(parts, fmt.Sprintf("+%d more", len(pairs)-limit))
			break
		}
		parts = append(parts, fmt.Sprintf("`%s` %d", strings.ReplaceAll(entry.key, "|", "/"), entry.count))
	}
	return strings.Join(parts, ", ")
}

func renderMarkdown(measured coverage) string {
	var out strings.Builder
	out.WriteString("# n8n template coverage\n\n")
	out.WriteString("<!-- Generated by go test ./internal/interop/n8n/templates -update-baseline. Do not edit by hand. -->\n\n")
	out.WriteString("How many of n8n.io's most-viewed templates import into KilasFlow with nothing to replace (FEAT-274c4p).\n")
	out.WriteString("The templates are third-party and never committed: only ids, counts and n8n node type names are.\n")
	out.WriteString("Fetch them with `scripts/template-corpus-sync.sh`, rescore with `make templates-baseline`.\n\n")
	fmt.Fprintf(&out, "Ranked by views on %s.\n\n", measured.RankedAt)
	out.WriteString("| Tier | Templates | Share |\n| --- | ---: | ---: |\n")
	fmt.Fprintf(&out, "| measured | %d | 100%% |\n", measured.Total)
	fmt.Fprintf(&out, "| imported | %d | %.1f%% |\n", measured.Imported, percent(measured.Imported, measured.Total))
	fmt.Fprintf(&out, "| **ready** (only credentials to attach) | **%d** | **%.1f%%** |\n", measured.Ready, percent(measured.Ready, measured.Total))
	fmt.Fprintf(&out, "| clean (no blocking issue, no credential) | %d | %.1f%% |\n\n", measured.Clean, percent(measured.Clean, measured.Total))
	out.WriteString("A template never carries its author's credentials, so attaching your own is the step every template import ends with, in n8n too. ")
	out.WriteString("Ready counts a credential as attachable only when KilasFlow has that credential type and the imported node accepts it.\n\n")
	out.WriteString("Ready is about the import report: nothing was run against the real services.\n\n")

	out.WriteString("## Greedy unlock order\n\n")
	out.WriteString("Each row is the node type that turns the most remaining templates ready once the rows above it are done.\n\n")
	out.WriteString("| # | n8n node type | Unlocks | Ready after |\n| ---: | --- | ---: | ---: |\n")
	for index, step := range measured.Greedy {
		fmt.Fprintf(&out, "| %d | `%s` | %d | %d (%.1f%%) |\n", index+1, step.Type, step.Unlocks, step.Ready, percent(step.Ready, measured.Total))
	}

	out.WriteString("\n## Blocking node types\n\n")
	out.WriteString("Templates touched, templates it alone blocks, node instances, what blocked them, and what those instances are configured for.\n\n")
	out.WriteString("| n8n node type | Templates | Only blocker | Instances | Blocked on | Operations |\n| --- | ---: | ---: | ---: | --- | --- |\n")
	for index, entry := range measured.Blockers {
		if index == 60 {
			fmt.Fprintf(&out, "\n%d more types block fewer templates; coverage.json lists them all.\n", len(measured.Blockers)-60)
			break
		}
		fmt.Fprintf(&out, "| `%s` | %d | %d | %d | %s | %s |\n", entry.Type, entry.Templates, entry.Only, entry.Instances, topEntries(entry.Reasons, 3), topEntries(entry.Operations, 3))
	}

	var refused []string
	for _, score := range measured.Templates {
		if !score.Imported {
			refused = append(refused, fmt.Sprintf("- %d: %s", score.Template, score.Refusal))
		}
	}
	if len(refused) > 0 {
		out.WriteString("\n## Refused by the importer\n\n")
		out.WriteString(strings.Join(refused, "\n"))
		out.WriteString("\n")
	}
	return out.String()
}
