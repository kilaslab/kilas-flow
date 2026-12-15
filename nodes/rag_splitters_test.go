package nodes_test

import (
	"context"
	"reflect"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/engine"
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
