package nodes_test

import (
	"context"
	"fmt"
	"math/rand"
	"reflect"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

func TestCharacterSplitterJoinsPiecesUpToTheChunkSize(t *testing.T) {
	t.Parallel()

	text := "one\n\ntwo\n\nthree\n\nfour"
	got := nodes.SplitCharacterForTest(text, "\n\n", 10, 0)
	want := []string{"one\n\ntwo", "three", "four"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("chunks = %q, want %q", got, want)
	}
	// The overlap repeats whole trailing pieces that fit in it.
	got = nodes.SplitCharacterForTest("aa bb cc dd ee", " ", 8, 3)
	want = []string{"aa bb cc", "cc dd ee"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("overlapping chunks = %q, want %q", got, want)
	}
	// A piece longer than the chunk size stays whole.
	got = nodes.SplitCharacterForTest("short|averyveryverylongpiece|tail", "|", 6, 0)
	want = []string{"short", "averyveryverylongpiece", "tail"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("long piece chunks = %q, want %q", got, want)
	}
	// No separator: every character is a piece.
	got = nodes.SplitCharacterForTest("abcdefg", "", 3, 1)
	want = []string{"abc", "cde", "efg"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("character chunks = %q, want %q", got, want)
	}
}

func TestTokenEstimateCoversTheTextAndCountsWords(t *testing.T) {
	t.Parallel()

	text := "Hello, world! It's 2026 and internationalisation   matters."
	tokens := nodes.EstimateTokensForTest(text)
	if strings.Join(tokens, "") != text {
		t.Fatalf("tokens %q do not rebuild the text", tokens)
	}
	want := []string{"Hello", ",", " world", "!", " It", "'s", " 202", "6", " and", " int", "erna", "tion", "alis", "atio", "n", "   ", "matters", "."}
	if !reflect.DeepEqual(tokens, want) {
		t.Fatalf("tokens = %q\nwant     %q", tokens, want)
	}
}

func TestTokenSplitterSlidesAWindowOfTokens(t *testing.T) {
	t.Parallel()

	got := nodes.SplitTokensForTest("one two three four five six", 3, 1)
	want := []string{"one two three", " three four five", " five six"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("chunks = %q, want %q", got, want)
	}
}

// The loader chunks with the strategy of the splitter connected to it.
func TestDocumentLoaderUsesTheConnectedSplittersStrategy(t *testing.T) {
	t.Parallel()

	loader := engine.ExecutorFunc(nodes.ExecuteDocumentLoaderForTest)
	load := func(splitter workflow.NodeOutput) []string {
		t.Helper()
		output, err := loader.Execute(context.Background(), workflow.IRNode{
			ID: "load", Name: "Loader", Type: nodes.DocumentLoaderNodeType, TypeVersion: workflow.V(1),
			Parameters: map[string]any{"textField": "text"},
		}, workflow.NodeInput{
			"main":     {{JSON: map[string]any{"text": "alpha;beta;gamma;delta"}}},
			"splitter": splitter[0],
		}, engine.Request{})
		if err != nil {
			t.Fatalf("loader: %v", err)
		}
		chunks := make([]string, 0, len(output[0]))
		for _, document := range output[0] {
			chunks = append(chunks, document.JSON["pageContent"].(string))
		}
		return chunks
	}

	character, err := nodes.ExecuteCharacterTextSplitterForTest(context.Background(), workflow.IRNode{
		ID: "split", Name: "Split", Type: nodes.CharacterTextSplitterNodeType, TypeVersion: workflow.V(1),
		Parameters: map[string]any{"separator": ";", "chunkSize": 11.0, "chunkOverlap": 0.0},
	}, nil, engine.Request{})
	if err != nil {
		t.Fatal(err)
	}
	if got, want := load(character), []string{"alpha;beta", "gamma;delta"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("character chunks = %q, want %q", got, want)
	}

	token, err := nodes.ExecuteTokenTextSplitterForTest(context.Background(), workflow.IRNode{
		ID: "split", Name: "Split", Type: nodes.TokenTextSplitterNodeType, TypeVersion: workflow.V(1),
		Parameters: map[string]any{"chunkSize": 4.0},
	}, nil, engine.Request{})
	if err != nil {
		t.Fatal(err)
	}
	// alpha ; beta ; | gamma ; delta — four estimated tokens a chunk, no overlap.
	if got, want := load(token), []string{"alpha;beta;", "gamma;delta"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("token chunks = %q, want %q", got, want)
	}
}

// With no separator the splitter walks character offsets instead of holding a
// string per character; it must chunk exactly as the generic merge does.
func TestCharacterSplitterWithoutASeparatorMatchesTheGenericMerge(t *testing.T) {
	t.Parallel()

	alphabet := []rune("ab é😀\n\t")
	random := rand.New(rand.NewSource(7))
	for round := 0; round < 400; round++ {
		runes := make([]rune, random.Intn(60))
		for index := range runes {
			runes[index] = alphabet[random.Intn(len(alphabet))]
		}
		text := string(runes)
		size := 1 + random.Intn(12)
		overlap := random.Intn(size + 2)
		got := nodes.SplitCharacterForTest(text, "", size, overlap)
		effective := overlap
		if effective >= size {
			effective = 0
		}
		want := nodes.MergeRunePiecesForTest(text, size, effective)
		if len(got) == 0 && len(want) == 0 {
			continue
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("text %q size %d overlap %d:\n got %q\nwant %q", text, size, overlap, got, want)
		}
	}
}

// Sizes nothing could honour are refused at save. Beside
// TestCharacterSplitterBoundaries, which calls the splitting functions and so
// never reaches the node's parameters.
func TestSizedSplittersRefuseSizesTheyCannotHonour(t *testing.T) {
	t.Parallel()

	registry := node.NewRegistry()
	if err := nodes.RegisterAll(registry); err != nil {
		t.Fatalf("RegisterAll() error = %v", err)
	}
	for _, nodeType := range []string{nodes.TextSplitterNodeType, nodes.CharacterTextSplitterNodeType, nodes.TokenTextSplitterNodeType} {
		definition, _ := registry.Lookup(nodeType, workflow.V(1))
		for want, parameters := range map[string]map[string]any{
			"chunkSize must be a whole number from 1 to 1000000":    {"chunkSize": 1.5},
			"chunkSize must be a whole number from 1 to 1000000, ":  {"chunkSize": 1e9},
			"chunkOverlap must be a whole number from 0 to 1000000": {"chunkOverlap": "abc"},
			"chunkOverlap must be smaller than chunkSize":           {"chunkSize": float64(10), "chunkOverlap": float64(10)},
		} {
			if err := checkOnTheWayIn(definition.Validate, definition.ValidateNew, workflow.Node{Parameters: parameters}); err == nil || !strings.Contains(err.Error(), want) {
				t.Errorf("%s %v: Validate() = %v, want %q", nodeType, parameters, err, want)
			}
		}
		if err := checkOnTheWayIn(definition.Validate, definition.ValidateNew, workflow.Node{Parameters: map[string]any{"chunkSize": float64(1), "chunkOverlap": float64(0)}}); err != nil {
			t.Errorf("%s: the smallest size was rejected: %v", nodeType, err)
		}
	}
}

// An expression in a splitter's field is read, and never stands in for the
// default or for its own stored form. Beside the refusals above, which are
// about values written in the node.
func TestSplittersReadTheirExpressions(t *testing.T) {
	t.Parallel()

	said := func(text string) map[string]any { return map[string]any{"mode": "expression", "value": text} }
	for name, execute := range map[string]func(context.Context, workflow.IRNode, workflow.NodeInput, engine.Request) (workflow.NodeOutput, error){
		"recursive": nodes.ExecuteTextSplitterForTest,
		"character": nodes.ExecuteCharacterTextSplitterForTest,
		"token":     nodes.ExecuteTokenTextSplitterForTest,
	} {
		run := func(size, separator string) (map[string]any, error) {
			output, err := execute(t.Context(), workflow.IRNode{ID: "s", Name: "Splitter", Parameters: map[string]any{
				"chunkSize": said(size), "chunkOverlap": said("{{ '7' }}"), "separator": said(separator),
			}}, nil, engine.Request{})
			if err != nil {
				return nil, err
			}
			return output[0][0].JSON["$ai"].(map[string]any), nil
		}
		descriptor, err := run("{{ 100 * 3 }}", "{{ '\\n\\n' }}")
		if err != nil || fmt.Sprint(descriptor["chunkSize"], descriptor["chunkOverlap"]) != "300 7" {
			t.Errorf("%s: descriptor = %v, %v", name, descriptor, err)
		}
		if name == "character" && descriptor["separator"] != "\n\n" {
			t.Errorf("separator = %q", descriptor["separator"])
		}
		for size, want := range map[string]string{"{{ $json.size }}": "the expression in chunkSize gave nothing", "{{ 0 }}": "chunkSize must be a whole number"} {
			if _, err := run(size, "-"); err == nil || !strings.Contains(err.Error(), want) {
				t.Errorf("%s %s: %v, want %q", name, size, err, want)
			}
		}
	}
}

func TestCharacterSplitterBoundaries(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name, text, separator string
		size, overlap         int
		want                  []string
	}{
		{"empty text", "", "\n\n", 10, 0, nil},
		{"whitespace only", " \n \t ", "", 3, 1, nil},
		{"separator not found", "no breaks in this text", "|", 5, 0, []string{"no breaks in this text"}},
		{"overlap equal to size is none", "abcdef", "", 3, 3, []string{"abc", "def"}},
		{"overlap above size is none", "abcdef", "", 3, 9, []string{"abc", "def"}},
		{"multi-byte runes count as one", "ééééé", "", 2, 0, []string{"éé", "éé", "é"}},
		{"emoji with overlap", "😀😁😂🤣", "", 3, 1, []string{"😀😁😂", "😂🤣"}},
		{"long word between short ones", "a " + strings.Repeat("x", 30) + " b", " ", 10, 2, []string{"a", strings.Repeat("x", 30), "b"}},
		{"separator only", "||||", "|", 5, 0, nil},
	}
	for _, test := range cases {
		got := nodes.SplitCharacterForTest(test.text, test.separator, test.size, test.overlap)
		if len(got) == 0 && len(test.want) == 0 {
			continue
		}
		if !reflect.DeepEqual(got, test.want) {
			t.Errorf("%s: chunks = %q, want %q", test.name, got, test.want)
		}
	}
}

func TestTokenEstimateRebuildsAnyText(t *testing.T) {
	t.Parallel()

	for _, text := range []string{
		"",
		strings.Repeat("ü", 21), // a long multi-byte word, cut every 4 characters
		"\xff\xfe\xfd\xfc\xfb\xfa\xf9\xf8\xf7abc", // invalid UTF-8 in a long run
		"日本語のテキストはスペースなしで書かれる",
		strings.Repeat(" ", 17) + "end",
	} {
		tokens := nodes.EstimateTokensForTest(text)
		if strings.Join(tokens, "") != text {
			t.Errorf("tokens %q do not rebuild %q", tokens, text)
		}
		for _, token := range tokens {
			if token == "" {
				t.Errorf("an empty token in %q", tokens)
			}
		}
	}
	long := nodes.EstimateTokensForTest(strings.Repeat("ü", 21))
	if len(long) != 6 || long[0] != "üüüü" || long[5] != "ü" {
		t.Errorf("a 21-character word = %q, want five of four and one of one", long)
	}
}

func TestTokenSplitterBoundaries(t *testing.T) {
	t.Parallel()

	if got := nodes.SplitTokensForTest("", 5, 1); len(got) != 0 {
		t.Errorf("empty text = %q", got)
	}
	if got := nodes.SplitTokensForTest("   \n  ", 2, 0); len(got) != 0 {
		t.Errorf("whitespace only = %q", got)
	}
	// An overlap at or above the size is no overlap, not an endless loop.
	for _, overlap := range []int{3, 7} {
		if got, want := nodes.SplitTokensForTest("one two three four", 3, overlap), []string{"one two three", " four"}; !reflect.DeepEqual(got, want) {
			t.Errorf("overlap %d: chunks = %q, want %q", overlap, got, want)
		}
	}
	// The text fits one chunk exactly: one chunk, not a trailing empty one.
	if got := nodes.SplitTokensForTest("one two", 3, 1); !reflect.DeepEqual(got, []string{"one two"}) {
		t.Errorf("one chunk = %q", got)
	}
}

// The overlap is repeated once, in whole words, and stays inside the chunk:
// it was added again for every kind of separator the text was tried at, joined
// to the next word, on top of a full chunk.
func TestRecursiveSplitterRepeatsTheOverlapOnceAndKeepsToTheSize(t *testing.T) {
	words := make([]string, 60)
	for index := range words {
		words[index] = fmt.Sprintf("w%02d", index)
	}
	chunks := nodes.SplitRecursiveForTest(strings.Join(words, " "), 60, 20)
	want := []string{
		strings.Join(words[0:15], " "), strings.Join(words[10:25], " "), strings.Join(words[20:35], " "),
		strings.Join(words[30:45], " "), strings.Join(words[40:55], " "), strings.Join(words[50:60], " "),
	}
	if !reflect.DeepEqual(chunks, want) {
		t.Errorf("chunks = %q, want %q", chunks, want)
	}
}

func TestRecursiveSplitterKeepsWhatStoodBetweenThePieces(t *testing.T) {
	long := strings.Repeat("long ", 12) + "end"
	chunks := nodes.SplitRecursiveForTest("One.\n\nTwo.\n\nThree is here.\n\n"+long+"\n\nLast.\n\nBye.", 30, 12)
	want := []string{
		"One.\n\nTwo.\n\nThree is here.",
		"long long long long long long", "long long long long long long", "long long long long end",
		"Last.\n\nBye.",
	}
	if !reflect.DeepEqual(chunks, want) {
		t.Errorf("chunks = %q, want %q", chunks, want)
	}
	for _, chunk := range chunks {
		if len(chunk) > 30 {
			t.Errorf("chunk %q is longer than its size", chunk)
		}
	}
}
