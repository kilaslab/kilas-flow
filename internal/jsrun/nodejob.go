package jsrun

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"strings"
)

// The Node.js engine's side of the runtime (internal/jsworker, node.go).
//
// The second engine runs the same scripts as goja: js/runtime.js, the modules
// and the vendored libraries, on V8 in a Node.js worker. What goja's half of
// this package does in Go around those scripts, internal/jsworker/node does in
// JavaScript. The analysis stays here, because goja's parser is what decides
// which code this server runs, whichever engine then runs it: the server
// analyses a body as it does for validation, and hands the worker the wrapped
// text and the roots, ready to use.

// NodeProgram is a job's code as a Node.js worker needs it: everything that
// Execute works out in process before it makes a VM.
type NodeProgram struct {
	// Text is the wrapped body, and Lines how many lines the user wrote.
	Text  string `json:"text"`
	Lines int    `json:"lines"`
	// Roots is the snapshot install reads, as JSON.
	Roots string `json:"roots"`
	// Where locates a comparator's one return, or is empty.
	Where string `json:"where,omitempty"`
	// Words are the failures the worker names itself, worded here so that the
	// two engines cannot come to say the same thing differently.
	Words map[string]string `json:"words"`
}

// NodeProgram analyses the job's code and prepares it for a Node.js worker.
// It fails as Execute does, with the same errors, for a body that does not
// parse or uses what this server does not run. It runs and compiles nothing.
func (job Job) NodeProgram() (NodeProgram, error) {
	mode := job.Mode.orDefault()
	ready, err := sharedAnalyses.prepare(job.Source, mode)
	if err != nil {
		return NodeProgram{}, err
	}
	roots, err := json.Marshal(job.Roots.snapshot(librariesFor(ready.analysis, nil)))
	if err != nil {
		return NodeProgram{}, fmt.Errorf("the node's context cannot be handed to code: %w", err)
	}
	program := NodeProgram{Text: ready.wrapped.text, Lines: ready.wrapped.lines, Roots: string(roots), Words: nodeWords(job.Limits, mode == ModeEachItem)}
	if mode == ModeComparator && len(ready.analysis.Returns) == 1 {
		program.Where = location(ready.analysis.Returns[0], -1)
	}
	return program, nil
}

func nodeWords(limits Limits, eachItem bool) map[string]string {
	return map[string]string{
		"time":            timedOut(limits.Timeout).Error(),
		"output":          outputTooLarge(limits).Error(),
		"staticData":      StaticDataLimitError().Error(),
		"callDepth":       callsTooDeep(limits).Error(),
		"neverSettles":    neverSettles().Error(),
		"hostCalls":       tooManyHostCalls(limits.MaxHostCalls, eachItem).Error(),
		"inlineHostCalls": inlineHostCalls(limits.MaxHostCalls, eachItem).Error(),
	}
}

// gojaSurface lists what a bare goja VM has, by the path of the object that
// has it. A V8 VM is cut down to it.
//
//go:embed nodesurface.json
var gojaSurface []byte

// NodeSources are the scripts a Node.js worker runs in every VM. They are the
// ones goja runs, byte for byte.
type NodeSources struct {
	Runtime string `json:"runtime"`
	// Modules and Order are the runtime's own modules, by name, and the order
	// they are installed in.
	Modules map[string]string `json:"modules"`
	Order   []string          `json:"order"`
	// Libraries are the vendored bundles, each a function that runs the bundle
	// and returns what it exports.
	Libraries map[string]string `json:"libraries"`
	// Surface is gojaSurface.
	Surface json.RawMessage `json:"surface"`
	// MaxFileBytes, MaxQueryBytes, MaxStaticDataBytes, MaxTimers and MaxBytesPerCall are this
	// package's bounds, which the worker's natives hold to as Go's do.
	MaxFileBytes       int64 `json:"maxFileBytes"`
	MaxQueryBytes      int   `json:"maxQueryBytes"`
	MaxStaticDataBytes int64 `json:"maxStaticDataBytes"`
	MaxTimers          int   `json:"maxTimers"`
	MaxBytesPerCall    int   `json:"maxBytesPerCall"`
	MaxPBKDF2Rounds    int   `json:"maxPBKDF2Rounds"`
	MaxScryptCost      int   `json:"maxScryptCost"`
	// Hashes and Ciphers are the names crypto lists; Digests maps a name in
	// lower case to its hash, and CipherModes to its mode and key length.
	Hashes      []string          `json:"hashes"`
	Ciphers     []string          `json:"ciphers"`
	Digests     map[string]string `json:"digests"`
	CipherModes map[string][2]any `json:"cipherModes"`
	// Currencies and CurrencyLocales are the ones goja's Intl formats money
	// in; it refuses any other by name, and so does the worker.
	Currencies      []string `json:"currencies"`
	CurrencyLocales []string `json:"currencyLocales"`
}

// SourcesForNode reads the runtime's scripts out of the binary.
func SourcesForNode() (NodeSources, error) {
	sources := NodeSources{
		Runtime: runtimeSource, Modules: map[string]string{}, Order: moduleOrder, Libraries: map[string]string{}, Surface: gojaSurface,
		MaxFileBytes: MaxFileBytes, MaxQueryBytes: MaxQueryBytes, MaxStaticDataBytes: MaxStaticDataBytes, MaxTimers: maxTimers, MaxBytesPerCall: MaxBytesPerCall,
		MaxPBKDF2Rounds: MaxPBKDF2Rounds, MaxScryptCost: MaxScryptCost,
		Hashes: digestListed, Ciphers: cipherListed, Digests: digestLookup, CipherModes: map[string][2]any{},
		Currencies: strings.Fields(verifiedCurrencies), CurrencyLocales: sortedKeys(currencyForms),
	}
	for _, name := range moduleOrder {
		source, err := moduleSources.ReadFile("js/modules/" + name + ".js")
		if err != nil {
			return NodeSources{}, fmt.Errorf("jsrun: module %s: %w", name, err)
		}
		sources.Modules[name] = string(source)
	}
	for name, lib := range libraries {
		sources.Libraries[name] = "(function () {\n" + lib.source() + "\n;return " + lib.exportExpression + ";\n})"
	}
	for name, spec := range cipherLookup {
		sources.CipherModes[name] = [2]any{spec.mode, spec.keyLength}
	}
	return sources, nil
}
