package nodes

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// The Character and Token text splitters. Both are cluster sub-nodes like the
// Recursive Character Text Splitter: they hand the Default Data Loader a
// descriptor over ai_textSplitter, and the loader chunks with the strategy it
// names.

const (
	CharacterTextSplitterExecutorID = "core.characterTextSplitter"
	TokenTextSplitterExecutorID     = "core.tokenTextSplitter"
	CharacterTextSplitterNodeType   = "kilasflow.characterTextSplitter"
	TokenTextSplitterNodeType       = "kilasflow.tokenTextSplitter"

	splitterStrategyRecursive = "recursive"
	splitterStrategyCharacter = "character"
	splitterStrategyToken     = "token"

	// n8n's defaults for both nodes: 1000 per chunk, no overlap, and for the
	// character splitter an empty separator (every character is a piece).
	DefaultCharacterSplitterSize    = 1000
	DefaultCharacterSplitterOverlap = 0
	DefaultTokenSplitterSize        = 1000
	DefaultTokenSplitterOverlap     = 0
	// MaxSplitterChunkSize is far past any embeddings model's input, and stops
	// a mistyped size.
	MaxSplitterChunkSize = 1_000_000
)

// checkSplitterSizes checks the two sizes of a text splitter.
func checkSplitterSizes(n workflow.Node) error {
	size, overlap := 0, 0
	var err error
	if raw := n.Parameters["chunkSize"]; !unwritten(raw) {
		if size, err = wholeInRange(raw, "chunkSize", 1, MaxSplitterChunkSize); err != nil {
			return err
		}
	}
	if raw := n.Parameters["chunkOverlap"]; !unwritten(raw) {
		if overlap, err = wholeInRange(raw, "chunkOverlap", 0, MaxSplitterChunkSize); err != nil {
			return err
		}
	}
	if size > 0 && overlap >= size {
		return fmt.Errorf("chunkOverlap must be smaller than chunkSize")
	}
	return nil
}

func characterTextSplitterNode() node.Definition {
	return node.Definition{
		Type:        CharacterTextSplitterNodeType,
		Version:     workflow.V(1),
		DisplayName: "Character Text Splitter",
		Description: "Splits documents on one separator, then joins the pieces into chunks of at most Chunk size characters.",
		Category:    "AI",
		Group:       []node.NodeGroup{node.GroupTransform},
		Icon:        &node.NodeIcon{Light: "builtin:type"},
		IconColor:   "#a855f7",
		Outputs:     []workflow.Port{{Name: "splitter", Kind: workflow.ConnectionTextSplitter}},
		Parameters: []node.PropertyDefinition{
			{
				Key: "separator", Label: "Separator", Kind: node.PropertyString, Default: "",
				Description: "Text the document is split on before pieces are joined into chunks. Empty splits between every character.",
			},
			{
				Key: "chunkSize", Label: "Chunk size", Kind: node.PropertyNumber, Default: float64(DefaultCharacterSplitterSize),
				Description: "Maximum characters in one chunk. A single piece longer than this stays one chunk.",
			},
			{
				Key: "chunkOverlap", Label: "Chunk overlap", Kind: node.PropertyNumber, Default: float64(DefaultCharacterSplitterOverlap),
				Description: "Characters of whole pieces repeated from the previous chunk.",
			},
		},
		SharedSettings: sharedSettings(),
		ExecutorID:     CharacterTextSplitterExecutorID,
		ValidateNew:    checkSplitterSizes,
		Codex:          &node.NodeCodex{Categories: []string{"AI"}, Subcategories: map[string][]string{"AI": {"Text Splitters"}}},
	}
}

func tokenTextSplitterNode() node.Definition {
	return node.Definition{
		Type:        TokenTextSplitterNodeType,
		Version:     workflow.V(1),
		DisplayName: "Token Splitter",
		Description: "Splits documents into chunks of at most Chunk size tokens. Tokens are estimated, not counted with a model's tokenizer.",
		Category:    "AI",
		Group:       []node.NodeGroup{node.GroupTransform},
		Icon:        &node.NodeIcon{Light: "builtin:coins"},
		IconColor:   "#a855f7",
		Outputs:     []workflow.Port{{Name: "splitter", Kind: workflow.ConnectionTextSplitter}},
		Parameters: []node.PropertyDefinition{
			{
				Key: "chunkSize", Label: "Chunk size", Kind: node.PropertyNumber, Default: float64(DefaultTokenSplitterSize),
				Description: "Maximum estimated tokens in one chunk. A word, a run of up to three digits, a run of punctuation " +
					"or a run of whitespace is one token; a piece longer than 8 characters is one token per 4 characters.",
			},
			{
				Key: "chunkOverlap", Label: "Chunk overlap", Kind: node.PropertyNumber, Default: float64(DefaultTokenSplitterOverlap),
				Description: "Estimated tokens repeated from the end of the previous chunk.",
			},
		},
		SharedSettings: sharedSettings(),
		ExecutorID:     TokenTextSplitterExecutorID,
		ValidateNew:    checkSplitterSizes,
		Codex:          &node.NodeCodex{Categories: []string{"AI"}, Subcategories: map[string][]string{"AI": {"Text Splitters"}}},
	}
}

func executeCharacterTextSplitter(ctx context.Context, ir workflow.IRNode, input workflow.NodeInput, request engine.Request) (workflow.NodeOutput, error) {
	ir, err := resolvedSplitter(ctx, ir, input, request)
	if err != nil {
		return nil, err
	}
	descriptor := splitterDescriptor(ir, splitterStrategyCharacter, DefaultCharacterSplitterSize, DefaultCharacterSplitterOverlap)
	separator := ""
	if raw, present := ir.Parameters["separator"]; present && raw != nil {
		separator = textValue(raw, "")
	}
	descriptor["separator"] = separator
	return workflow.NodeOutput{[]workflow.Item{{JSON: map[string]any{descriptorKey: descriptor}}}}, nil
}

func executeTokenTextSplitter(ctx context.Context, ir workflow.IRNode, input workflow.NodeInput, request engine.Request) (workflow.NodeOutput, error) {
	ir, err := resolvedSplitter(ctx, ir, input, request)
	if err != nil {
		return nil, err
	}
	descriptor := splitterDescriptor(ir, splitterStrategyToken, DefaultTokenSplitterSize, DefaultTokenSplitterOverlap)
	return workflow.NodeOutput{[]workflow.Item{{JSON: map[string]any{descriptorKey: descriptor}}}}, nil
}

// resolvedSplitter is a text splitter with the values of its expressions, held
// to the sizes a written one may have.
func resolvedSplitter(ctx context.Context, written workflow.IRNode, input workflow.NodeInput, request engine.Request) (workflow.IRNode, error) {
	if err := ctx.Err(); err != nil {
		return written, err
	}
	ir, err := resolvedOnce(written, input, request)
	if err != nil || !holdsExpressionMarker(written.Parameters) {
		return ir, err
	}
	if err := checkSplitterSizes(workflow.Node{Parameters: ir.Parameters}); err != nil {
		return ir, fmt.Errorf("node %q: %w", ir.Name, err)
	}
	return ir, nil
}

func splitterDescriptor(ir workflow.IRNode, strategy string, defaultSize, defaultOverlap int) map[string]any {
	chunkSize := int(numberValue(ir.Parameters["chunkSize"]))
	if chunkSize <= 0 {
		chunkSize = defaultSize
	}
	chunkOverlap := defaultOverlap
	if raw, present := ir.Parameters["chunkOverlap"]; present && raw != nil {
		chunkOverlap = int(numberValue(raw))
	}
	if chunkOverlap < 0 || chunkOverlap >= chunkSize {
		chunkOverlap = 0
	}
	return map[string]any{
		"kind":         splitterDescriptorKind,
		"strategy":     strategy,
		"nodeName":     ir.Name,
		"chunkSize":    chunkSize,
		"chunkOverlap": chunkOverlap,
	}
}

// splitterConfig is how the Default Data Loader chunks: the connected
// splitter's strategy and sizes, or the recursive defaults with none.
type splitterConfig struct {
	strategy     string
	chunkSize    int
	chunkOverlap int
	separator    string
}

func splitterConfigOf(items []workflow.Item) splitterConfig {
	chunkSize, chunkOverlap := splitterSettings(items)
	config := splitterConfig{strategy: splitterStrategyRecursive, chunkSize: chunkSize, chunkOverlap: chunkOverlap}
	descriptor, found, err := soleDescriptor(items, "splitter")
	if err != nil || !found {
		return config
	}
	switch strategy := textValue(descriptor["strategy"], ""); strategy {
	case splitterStrategyCharacter, splitterStrategyToken:
		config.strategy = strategy
	}
	config.separator = textValue(descriptor["separator"], "")
	return config
}

func (config splitterConfig) split(text string) []string {
	switch config.strategy {
	case splitterStrategyCharacter:
		return splitCharacter(text, config.separator, config.chunkSize, config.chunkOverlap)
	case splitterStrategyToken:
		return splitTokens(text, config.chunkSize, config.chunkOverlap)
	default:
		return splitRecursive(text, config.chunkSize, config.chunkOverlap, nil)
	}
}

// splitCharacter splits on the separator (or between characters when it is
// empty), drops empty pieces, and joins consecutive pieces with the separator
// into chunks of at most chunkSize characters. The next chunk starts with as
// many whole trailing pieces of the last one as fit in chunkOverlap. A piece
// longer than chunkSize is a chunk of its own.
func splitCharacter(text, separator string, chunkSize, overlap int) []string {
	if chunkSize <= 0 {
		chunkSize = DefaultCharacterSplitterSize
	}
	if overlap < 0 || overlap >= chunkSize {
		overlap = 0
	}
	if separator == "" {
		return splitCharacterRunes(text, chunkSize, overlap)
	}
	pieces := strings.Split(text, separator)
	kept := pieces[:0]
	for _, piece := range pieces {
		if piece != "" {
			kept = append(kept, piece)
		}
	}
	return mergePieces(kept, separator, chunkSize, overlap)
}

// splitCharacterRunes is splitCharacter with no separator, where every
// character is a piece: windows of chunkSize characters, each starting
// chunkSize-overlap after the last, trimmed, empty ones dropped. It walks the
// text's rune offsets rather than holding a string per character, which
// would cost 16 bytes of slice for every byte of an ASCII document.
func splitCharacterRunes(text string, chunkSize, overlap int) []string {
	offsets := make([]int, 0, len(text)/2+1)
	for offset := range text {
		offsets = append(offsets, offset)
	}
	count := len(offsets)
	offsets = append(offsets, len(text))
	step := chunkSize - overlap
	chunks := make([]string, 0, count/step+1)
	for start := 0; start < count; start += step {
		end := start + chunkSize
		if end > count {
			end = count
		}
		if chunk := strings.TrimSpace(text[offsets[start]:offsets[end]]); chunk != "" {
			chunks = append(chunks, chunk)
		}
		if end == count {
			break
		}
	}
	return chunks
}

func mergePieces(pieces []string, separator string, chunkSize, overlap int) []string {
	separatorLength := utf8.RuneCountInString(separator)
	chunks := make([]string, 0)
	window := make([]string, 0)
	total := 0
	joined := func(extra int) int {
		if len(window) > 0 {
			return total + separatorLength + extra
		}
		return extra
	}
	emit := func() {
		if chunk := strings.TrimSpace(strings.Join(window, separator)); chunk != "" {
			chunks = append(chunks, chunk)
		}
	}
	for _, piece := range pieces {
		length := utf8.RuneCountInString(piece)
		if len(window) > 0 && joined(length) > chunkSize {
			emit()
			// Keep the last whole pieces that fit the overlap and still
			// leave room for this piece.
			for len(window) > 0 && (total > overlap || joined(length) > chunkSize) {
				total -= utf8.RuneCountInString(window[0])
				if len(window) > 1 {
					total -= separatorLength
				}
				window = window[1:]
			}
		}
		total = joined(length)
		window = append(window, piece)
	}
	if len(window) > 0 {
		emit()
	}
	return chunks
}

// tokenPieces is the estimate's pre-tokeniser: a contraction suffix, a word
// with its leading space, up to three digits with a leading space, a run of
// other symbols with a leading space, or a run of whitespace — the same
// classes a byte-pair tokenizer such as cl100k_base splits on before it
// merges, without its learned merges.
var tokenPieces = regexp.MustCompile(`'(?:[sdmtSDMT]|ll|ve|re|LL|VE|RE)| ?\p{L}+| ?\p{N}{1,3}| ?[^\s\p{L}\p{N}]+|\s+`)

// estimateTokens cuts text into estimated tokens whose concatenation is the
// text. Each pre-token is one token; a pre-token longer than 8 characters
// (a long or rare word, a run of symbols, a long whitespace run) is cut every
// 4 characters, about what a byte-pair tokenizer spends on text it has not
// learned. The estimate is tuned for Latin-script prose; it counts fewer
// tokens than cl100k_base for scripts written without spaces.
func estimateTokens(text string) []string {
	tokens := make([]string, 0, len(text)/4+1)
	// A long piece is cut at byte offsets on character boundaries, so the
	// tokens are substrings of the text even where it is not valid UTF-8.
	add := func(piece string) {
		if utf8.RuneCountInString(piece) <= 8 {
			tokens = append(tokens, piece)
			return
		}
		for len(piece) > 0 {
			end := 0
			for runes := 0; runes < 4 && end < len(piece); runes++ {
				_, size := utf8.DecodeRuneInString(piece[end:])
				end += size
			}
			tokens = append(tokens, piece[:end])
			piece = piece[end:]
		}
	}
	previous := 0
	for _, bounds := range tokenPieces.FindAllStringIndex(text, -1) {
		if bounds[0] > previous {
			add(text[previous:bounds[0]])
		}
		add(text[bounds[0]:bounds[1]])
		previous = bounds[1]
	}
	if previous < len(text) {
		add(text[previous:])
	}
	return tokens
}

// splitTokens slides a window of chunkSize estimated tokens over the text,
// moving chunkSize-overlap tokens each step, as a token splitter does with
// real tokens.
func splitTokens(text string, chunkSize, overlap int) []string {
	if chunkSize <= 0 {
		chunkSize = DefaultTokenSplitterSize
	}
	if overlap < 0 || overlap >= chunkSize {
		overlap = 0
	}
	tokens := estimateTokens(text)
	step := chunkSize - overlap
	chunks := make([]string, 0, len(tokens)/step+1)
	for start := 0; start < len(tokens); start += step {
		end := start + chunkSize
		if end > len(tokens) {
			end = len(tokens)
		}
		if chunk := strings.Join(tokens[start:end], ""); strings.TrimSpace(chunk) != "" {
			chunks = append(chunks, chunk)
		}
		if end == len(tokens) {
			break
		}
	}
	return chunks
}
