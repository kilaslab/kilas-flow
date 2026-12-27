package jsrun

import (
	"container/list"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"runtime"
	"sync"
)

// compileSlots bounds how many bodies are parsed and compiled at once across
// the process. Neither can be interrupted, and both run for the importer and
// for validation as well as for a run, so without a bound a burst of hostile
// bodies could hold every core; with it, they hold at most as many as the
// scripts themselves may. Asked for with the first, since the server settles as it
// starts how many CPUs it uses.
var compileSlots = sync.OnceValue(func() chan struct{} { return make(chan struct{}, runtime.GOMAXPROCS(0)) })

// prepared is a body ready to run: analysed, and compiled when it can run.
type prepared struct {
	program  *program
	analysis Analysis
	wrapped  wrapped
	// callSites are the calls whose callee an error can be worded with, as
	// V8 words it. Only a compiled body has them.
	callSites map[position]callSite
}

// programCache keeps the most recently used compiled bodies. A compiled
// program holds no VM state, so one entry serves every execution of that
// body, across tenants.
type programCache struct {
	// compiled says whether the cache keeps compiled programs, or only what
	// the analysis found.
	compiled bool
	mu       sync.Mutex
	limit    int
	// text is how many bytes of code the entries hold, maxCachedText at most.
	text    int
	entries map[string]*list.Element
	order   *list.List
	hits    int
	misses  int
}

// maxCachedText bounds the code a cache holds on to. Thousands of ordinary bodies
// fit; without it as many of the largest would fill a small server.
const maxCachedText = 8 << 20

type cacheEntry struct {
	key      string
	prepared *prepared
}

// sharedPrograms keeps the compiled bodies the process runs. A server whose
// scripts run in workers compiles nothing into it: its workers do.
var sharedPrograms = newProgramCache(512, true)

// sharedAnalyses keeps what Analyze found, for validation and the importer,
// which read a body again at every save and every execution. It holds no
// compiled program: Analyze does not compile.
var sharedAnalyses = newProgramCache(4096, false)

func newProgramCache(limit int, compiled bool) *programCache {
	return &programCache{compiled: compiled, limit: limit, entries: map[string]*list.Element{}, order: list.New()}
}

// programKey names one compiled body. The match timeout is part of it
// because goja bakes it into every regular expression it compiles.
func programKey(source string, mode Mode) string {
	digest := sha256.New()
	fmt.Fprintf(digest, "%s\x00%s\x00%d\x00", wrapperVersion, mode, currentMatchTimeout())
	digest.Write([]byte(source))
	return hex.EncodeToString(digest.Sum(nil))
}

// prepare parses, checks, analyses and compiles a body, or returns the cached
// result. A body that is refused or does not parse is never cached: it fails
// quickly every time, and caching it would only hold its text.
func (cache *programCache) prepare(source string, mode Mode) (*prepared, error) {
	mode = mode.orDefault()
	key := programKey(source, mode)
	if hit := cache.get(key); hit != nil {
		return hit, nil
	}
	if err := checkSourceSize(source); err != nil {
		return nil, err
	}
	slots := compileSlots()
	slots <- struct{}{}
	defer func() { <-slots }()
	w := wrap(source, mode)
	parsed, err := parseWrapped(w)
	if err != nil {
		return nil, err
	}
	body, err := checkShape(parsed, w)
	if err != nil {
		return nil, err
	}
	analysis := inspect(body, w)
	if len(analysis.Unsupported) > 0 {
		return &prepared{analysis: analysis, wrapped: w}, &UnsupportedError{Found: analysis.Unsupported}
	}
	ready := &prepared{analysis: analysis, wrapped: w}
	if !cache.compiled {
		// Analyze parses and inspects; it never compiles. goja works out
		// constant expressions while compiling, in setup that nothing
		// interrupts, so a body is compiled only where it is to run: in a
		// worker, where the pool's deadline and the address-space limit hold.
		// The few mistakes only the compiler sees (a `let` declared twice)
		// are reported when the node runs.
		cache.put(key, ready)
		return ready, nil
	}
	ready.callSites = prepareRewording(parsed)
	compiled, err := compileProgram(parsed, w)
	if err != nil {
		return nil, err
	}
	ready.program = compiled
	cache.put(key, ready)
	return ready, nil
}

func (cache *programCache) get(key string) *prepared {
	cache.mu.Lock()
	defer cache.mu.Unlock()
	element, ok := cache.entries[key]
	if !ok {
		cache.misses++
		return nil
	}
	cache.hits++
	cache.order.MoveToFront(element)
	return element.Value.(*cacheEntry).prepared
}

func (cache *programCache) put(key string, ready *prepared) {
	cache.mu.Lock()
	defer cache.mu.Unlock()
	if element, ok := cache.entries[key]; ok {
		cache.order.MoveToFront(element)
		return
	}
	cache.entries[key] = cache.order.PushFront(&cacheEntry{key: key, prepared: ready})
	cache.text += len(ready.wrapped.text)
	for cache.order.Len() > cache.limit || cache.text > maxCachedText {
		oldest := cache.order.Remove(cache.order.Back()).(*cacheEntry)
		cache.text -= len(oldest.prepared.wrapped.text)
		delete(cache.entries, oldest.key)
	}
}
