package nodes

import (
	"context"
	"errors"
	"fmt"
	"hash/fnv"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"path"
	"regexp"
	"sort"
	"strings"
	"sync"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/expression"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// The Read/Write Files from Disk node's server-owned binding and type.
const (
	ReadWriteFileExecutorID = "core.readWriteFile"
	ReadWriteFileNodeType   = "kilasflow.readWriteFile"
)

// The node's operations, as n8n names them.
const (
	ReadWriteFileRead  = "read"
	ReadWriteFileWrite = "write"
)

// ReadWriteFileDisabledMessage is why the node refuses on a server whose
// operator has not given it a directory. It names the key and the variable
// so the person reading it knows who can change it and how.
const ReadWriteFileDisabledMessage = "this server does not allow file access; an operator can set files.root (KILASFLOW_FILES_ROOT) to give each tenant a folder of its own"

// ReadWriteFileReadOptionKeys and ReadWriteFileWriteOptionKeys are the
// options the node implements for each operation. The importer reports any
// other.
var (
	ReadWriteFileReadOptionKeys  = []string{"fileExtension", "fileName", "mimeType", "dataPropertyName", "literalBrackets", "allowNoMatch"}
	ReadWriteFileWriteOptionKeys = []string{"append"}
)

// The bounds of one read: how many files a selector may match, and how many
// bytes they may hold together, for one input item. A single file is bounded
// by binary.max_bytes. The walk bound stops a selector like /**/*.csv from
// listing a huge tree before it has matched anything, the depth bound stops it
// from descending a tree built to be deep, and the segment bound keeps one
// match, which costs segments x depth comparisons, small.
const (
	readWriteFileMaxFiles    = 1000
	readWriteFileMaxTotal    = 256 << 20
	readWriteFileMaxVisited  = 20000
	readWriteFileMaxSegments = 32
	readWriteFileMaxDepth    = 32
)

func readWriteFileNode() node.Definition {
	read := []node.VisibilityCondition{{Key: "operation", Equals: ReadWriteFileRead}}
	write := []node.VisibilityCondition{{Key: "operation", Equals: ReadWriteFileWrite}}
	return node.Definition{
		Type:        ReadWriteFileNodeType,
		Version:     workflow.V(1),
		DisplayName: "Read/Write Files from Disk",
		Description: "Reads files from, or writes a file to, this tenant's own folder on the server. Off unless the operator sets files.root.",
		Category:    "Files",
		Group:       []node.NodeGroup{node.GroupInput, node.GroupOutput},
		Icon:        &node.NodeIcon{Light: "builtin:folder-open"},
		IconColor:   "#0f766e",
		Subtitle:    "{{ $parameter.operation }}",
		Inputs:      mainInput(),
		Outputs:     mainOutput(),
		Parameters: []node.PropertyDefinition{
			{
				Key: "operation", Label: "Operation", Kind: node.PropertyOptions, Required: true, Default: ReadWriteFileRead,
				Options: []node.PropertyOption{
					{Label: "Read file(s) from disk", Value: ReadWriteFileRead},
					{Label: "Write file to disk", Value: ReadWriteFileWrite},
				},
				Description: "Every path is inside this tenant's folder: a leading / means that folder, never the server's own root.",
			},
			{
				Key: "fileSelector", Label: "File(s) selector", Kind: node.PropertyString, VisibleWhen: read,
				Description: "For example /data/*.csv. A file path, or a pattern: * and ? match within one folder, and ** matches any number of folders. [ ] and ( ) are literal unless Treat brackets and parentheses as literal is off, when [abc] matches one of the characters. Each matching file becomes an item with fileName, directory, fileExtension, mimeType, fileType and fileSize (a number of bytes). A selector that matches no file fails the item unless Allow no match is on.",
			},
			{
				Key: "fileName", Label: "File path and name", Kind: node.PropertyString, VisibleWhen: write,
				Description: "For example /data/report.csv: where the file is written. Missing folders are created.",
			},
			{
				Key: "dataPropertyName", Label: "Input binary field", Kind: node.PropertyString, Default: "data", VisibleWhen: write,
				Description: "The binary field on the item that holds the file to write.",
			},
			{
				Key: "options", Label: "Options", Kind: node.PropertyCollection,
				Fields: []node.PropertyDefinition{
					{Key: "fileExtension", Label: "File extension", Kind: node.PropertyString, VisibleWhen: read,
						Description: "Report this extension instead of the one in the file's name."},
					{Key: "fileName", Label: "File name", Kind: node.PropertyString, VisibleWhen: read,
						Description: "Name the file this instead of its name on disk."},
					{Key: "mimeType", Label: "MIME type", Kind: node.PropertyString, VisibleWhen: read,
						Description: "The file's media type. Empty detects it from the name and the bytes."},
					{Key: "dataPropertyName", Label: "Put output file in field", Kind: node.PropertyString, Default: "data", VisibleWhen: read,
						Description: "The binary field each file is read into."},
					{Key: "literalBrackets", Label: "Treat brackets and parentheses as literal", Kind: node.PropertyBoolean, Default: true, VisibleWhen: read,
						Description: "Match [ ] and ( ) as the characters themselves. Off, [abc] matches one of the characters, and a (a|b) group is refused rather than expanded."},
					{Key: "allowNoMatch", Label: "Allow no match", Kind: node.PropertyBoolean, Default: false, VisibleWhen: read,
						Description: "Return no items for a selector that matches no file, instead of failing the item."},
					{Key: "append", Label: "Append", Kind: node.PropertyBoolean, Default: false, VisibleWhen: write,
						Description: "Add to the end of an existing file instead of replacing it."},
				},
			},
		},
		SharedSettings: settingsSince020("A file whose name comes to nothing is written as .pdf, or under the name of its folder."),
		ExecutorID:     ReadWriteFileExecutorID,
		Validate:       validateReadWriteFileConfiguration,
	}
}

func validateReadWriteFileConfiguration(n workflow.Node) error {
	if expression.IsExpression(n.Parameters["operation"]) {
		return nil
	}
	operation := textValue(n.Parameters["operation"], ReadWriteFileRead)
	var known []string
	switch operation {
	case ReadWriteFileRead:
		known = ReadWriteFileReadOptionKeys
	case ReadWriteFileWrite:
		known = ReadWriteFileWriteOptionKeys
	default:
		return fmt.Errorf("operation must be read or write, not %q", operation)
	}
	options, _ := n.Parameters["options"].(map[string]any)
	for _, key := range sortedMapKeys(options) {
		if !containsString(known, key) {
			return fmt.Errorf("option %q is not supported when the operation is %s", key, operation)
		}
	}
	return nil
}

// ReadWriteFileExecutor runs the node inside files.root.
type ReadWriteFileExecutor struct {
	root     string
	maxBytes int64
}

// NewReadWriteFileExecutor binds the node to a root directory and a per-file
// size bound. An empty root makes every run fail with
// ReadWriteFileDisabledMessage.
func NewReadWriteFileExecutor(root string, maxBytes int64) ReadWriteFileExecutor {
	return ReadWriteFileExecutor{root: strings.TrimSpace(root), maxBytes: maxBytes}
}

// readWriteFileTenant is what may name a tenant's folder: the same shape the
// binary store accepts, so an identifier can never be a path of its own.
var readWriteFileTenant = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`)

// Execute reads or writes for each input item.
func (executor ReadWriteFileExecutor) Execute(ctx context.Context, ir workflow.IRNode, input workflow.NodeInput, request engine.Request) (workflow.NodeOutput, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	items := input["main"]
	if len(items) == 0 {
		return workflow.NodeOutput{[]workflow.Item{}}, nil
	}
	if executor.root == "" {
		return nil, fmt.Errorf("node %q: %s", ir.Name, ReadWriteFileDisabledMessage)
	}
	if request.Binaries == nil {
		return nil, fmt.Errorf("node %q: binary storage is not configured on this install (binary.root), and files are carried as binary data", ir.Name)
	}
	if executor.maxBytes <= 0 {
		return nil, fmt.Errorf("node %q: binary.max_bytes must be positive for file access", ir.Name)
	}
	folder, err := executor.tenantFolder(request.Execution.TenantID)
	if err != nil {
		return nil, fmt.Errorf("node %q: %w", ir.Name, err)
	}
	defer folder.Close()

	out := make([]workflow.Item, 0, len(items))
	for index, item := range items {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		context := expressionContext(item, input, request, index)
		parameters, err := expression.Resolve(ir.Parameters, context)
		if err != nil {
			return nil, fmt.Errorf("node %q: item %d: %w", ir.Name, request.ItemOffset+index+1, err)
		}
		var produced []workflow.Item
		switch operation := textValue(parameters["operation"], ReadWriteFileRead); operation {
		case ReadWriteFileRead:
			produced, err = executor.read(ctx, folder, parameters, item, request.Binaries)
		case ReadWriteFileWrite:
			if !workflow.KeepsOldResults(ir.Settings) {
				err = refuseNamelessFile(ir.Parameters["fileName"], textOf(parameters["fileName"]), context)
			}
			if err != nil {
				break
			}
			produced, err = executor.write(folder, strings.TrimSpace(request.Execution.TenantID), parameters, item, request.Binaries)
		default:
			err = fmt.Errorf("operation must be read or write, not %q", operation)
		}
		if err != nil {
			return nil, fmt.Errorf("node %q: item %d: %w", ir.Name, request.ItemOffset+index+1, err)
		}
		out = append(out, produced...)
	}
	return workflow.NodeOutput{out}, nil
}

// tenantFolder opens <root>/<tenant> as an os.Root of its own, creating it on
// first use.
//
// The tenant's folder, not files.root, is the boundary: every open below it
// refuses a path that climbs out with .., an absolute path, and a symbolic
// link whose target is outside the tenant's folder, another tenant's folder
// under the same files.root included, checked by the kernel walk rather than
// by inspecting the string. The folder itself must be a real directory: a
// tenant folder replaced by a link (which an os.Root opened on files.root
// would follow to another tenant's folder) is refused, and the folder that
// was opened is checked to be the one that was inspected.
//
// The absolute files.root never reaches the tenant: an error opening it is
// logged with the path and reported without it.
func (executor ReadWriteFileExecutor) tenantFolder(tenantID string) (*os.Root, error) {
	tenantID = strings.TrimSpace(tenantID)
	if !readWriteFileTenant.MatchString(tenantID) {
		return nil, errors.New("file access needs a tenant, and this run has none")
	}
	if err := os.MkdirAll(executor.root, 0o700); err != nil {
		slog.Default().Error("files.root could not be created", "files.root", executor.root, "error", err)
		return nil, errors.New("the server's file folder could not be created; an operator can find why in the server log")
	}
	base, err := os.OpenRoot(executor.root)
	if err != nil {
		slog.Default().Error("files.root could not be opened", "files.root", executor.root, "error", err)
		return nil, errors.New("the server's file folder could not be opened; an operator can find why in the server log")
	}
	defer base.Close()
	if err := base.Mkdir(tenantID, 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
		return nil, fmt.Errorf("the tenant's folder could not be created: %w", err)
	}
	inspected, err := base.Lstat(tenantID)
	if err != nil {
		return nil, fmt.Errorf("the tenant's folder could not be read: %w", err)
	}
	if !inspected.IsDir() {
		return nil, errors.New("the tenant's folder is not a folder (it may be a link); an operator has to replace it with a real folder")
	}
	folder, err := base.OpenRoot(tenantID)
	if err != nil {
		return nil, fmt.Errorf("the tenant's folder could not be opened: %w", err)
	}
	opened, err := folder.Stat(".")
	if err != nil || !os.SameFile(inspected, opened) {
		_ = folder.Close()
		return nil, errors.New("the tenant's folder changed while it was being opened; try again")
	}
	return folder, nil
}

// DeleteTenantFolder removes a tenant's folder under files.root and
// everything in it, for a tenant deletion. A tenant created later with the
// same id starts with an empty folder rather than the files of the one that
// was deleted.
//
// The id is matched against the entries files.root holds rather than joined
// onto it, so on a case-insensitive filesystem "ACME" never removes acme's
// folder, and a link standing in for the folder is removed as the link it is.
// With no files.root, or nothing there for the tenant, there is nothing to do.
func (executor ReadWriteFileExecutor) DeleteTenantFolder(tenantID string) error {
	tenantID = strings.TrimSpace(tenantID)
	if executor.root == "" || !readWriteFileTenant.MatchString(tenantID) {
		return nil
	}
	base, err := os.OpenRoot(executor.root)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("open files.root: %w", err)
	}
	defer base.Close()
	entries, err := fs.ReadDir(base.FS(), ".")
	if err != nil {
		return fmt.Errorf("read files.root: %w", err)
	}
	for _, entry := range entries {
		if entry.Name() == tenantID {
			err := base.RemoveAll(entry.Name())
			if err != nil {
				// A command of the tenant's may have closed a folder in it to the
				// user this process shares with it.
				_ = fs.WalkDir(base.FS(), entry.Name(), func(path string, found fs.DirEntry, _ error) error {
					if found != nil && found.IsDir() {
						_ = base.Chmod(path, 0o700)
					}
					return nil
				})
				err = base.RemoveAll(entry.Name())
			}
			if err != nil {
				return fmt.Errorf("remove the tenant's folder under files.root: %w", err)
			}
			return nil
		}
	}
	return nil
}

// tenantPath turns a path as a workflow wrote it into one relative to the
// tenant's folder. A leading slash (or several) names the folder itself, the
// way n8n's templates name /data; a backslash is read as a
// separator so a path written on Windows means the same here. A .. that
// climbs above the folder is refused here with a message that says so, before
// os.Root would refuse it with a less useful one.
func tenantPath(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", errors.New("the file path is empty")
	}
	if strings.ContainsRune(trimmed, 0) {
		return "", errors.New("the file path contains a NUL character")
	}
	if len(trimmed) >= 2 && trimmed[1] == ':' && ((trimmed[0] >= 'a' && trimmed[0] <= 'z') || (trimmed[0] >= 'A' && trimmed[0] <= 'Z')) {
		return "", fmt.Errorf("%q names a drive; paths here are inside the tenant's folder, written like /data/file.csv", raw)
	}
	slashed := strings.ReplaceAll(trimmed, `\`, "/")
	cleaned := path.Clean("/" + slashed)
	// path.Clean of a rooted path drops every .. that would climb above the
	// root, so the climb is detected on the unrooted form instead.
	if relative := path.Clean(strings.TrimLeft(slashed, "/")); relative == ".." || strings.HasPrefix(relative, "../") {
		return "", fmt.Errorf("%q leads outside the tenant's folder", raw)
	}
	relative := strings.TrimPrefix(cleaned, "/")
	if relative == "" {
		return ".", nil
	}
	return relative, nil
}

// --- Read ----------------------------------------------------------------------

func (executor ReadWriteFileExecutor) read(ctx context.Context, folder *os.Root, parameters map[string]any, item workflow.Item, store engine.BinaryStore) ([]workflow.Item, error) {
	selector := textOf(parameters["fileSelector"])
	pattern, err := tenantPath(selector)
	if err != nil {
		return nil, err
	}
	if braceAlternatives.MatchString(pattern) {
		return nil, fmt.Errorf("the selector %q uses {a,b} alternatives, which are not supported; use one Read node per pattern", selector)
	}
	options, _ := parameters["options"].(map[string]any)
	literalBrackets := boolParameter(options["literalBrackets"], true)
	if !literalBrackets && parenthesisGroup.MatchString(pattern) {
		return nil, fmt.Errorf("the selector %q uses a (a|b) group, which is not supported; use one Read node per pattern", selector)
	}
	compiled, err := compileSelector(pattern, literalBrackets)
	if err != nil {
		return nil, err
	}
	matches, err := matchFiles(ctx, folder, compiled)
	if err != nil {
		return nil, err
	}
	if len(matches) == 0 && !boolParameter(options["allowNoMatch"], false) {
		hint := ""
		if strings.ContainsAny(pattern, "[]()") {
			if literalBrackets {
				hint = "; if [ ] were meant as a character class, turn off Treat brackets and parentheses as literal"
			} else {
				hint = "; if [ ] were meant as the characters themselves, turn on Treat brackets and parentheses as literal"
			}
		}
		return nil, fmt.Errorf("no file(s) found: nothing matches the selector %q%s, or turn on Allow no match to return no items", selector, hint)
	}
	property := textValue(options["dataPropertyName"], "data")
	out := make([]workflow.Item, 0, len(matches))
	var total int64
	for _, match := range matches {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		file, size, err := openBounded(folder, match, executor.maxBytes)
		if err != nil {
			return nil, err
		}
		if total += size; total > readWriteFileMaxTotal {
			_ = file.Close()
			return nil, fmt.Errorf("the files %q matches hold more than %d bytes together; narrow the selector", selector, readWriteFileMaxTotal)
		}
		fileName := textValue(options["fileName"], path.Base(match))
		mediaType := strings.TrimSpace(textOf(options["mimeType"]))
		if mediaType == "" {
			mediaType = mediaTypeByName(fileName)
			if mediaType == "application/octet-stream" && size > 0 {
				start := make([]byte, 512)
				read, _ := io.ReadFull(io.NewSectionReader(file, 0, size), start)
				mediaType = http.DetectContentType(start[:read])
			}
		}
		extension := textValue(options["fileExtension"], strings.TrimPrefix(path.Ext(fileName), "."))
		reference, err := store.Put(fileName, mediaType, file)
		_ = file.Close()
		if err != nil {
			return nil, fmt.Errorf("store /%s: %w", match, err)
		}
		// fileSize is the number of bytes, where n8n writes a rounded
		// human-readable size ("1.2 kB"): a number can be compared and summed.
		fields := map[string]any{
			"fileName":      fileName,
			"directory":     "/" + strings.TrimPrefix(path.Dir("/"+match), "/"),
			"fileExtension": extension,
			"mimeType":      mediaType,
			"fileSize":      float64(reference.Size),
		}
		if kind := fileTypeOf(mediaType); kind != "" {
			fields["fileType"] = kind
		}
		out = append(out, workflow.Item{
			JSON:   fields,
			Binary: map[string]workflow.BinaryRef{property: reference},
			Paired: clonePaired(item.Paired),
		})
	}
	return out, nil
}

// braceAlternatives is a {a,b} group, which a glob library would expand and
// this matcher would read literally. Refused rather than matched wrongly.
var braceAlternatives = regexp.MustCompile(`\{[^{}]*,[^{}]*\}`)

// parenthesisGroup is a (a|b) group, which n8n's glob reads as alternatives
// when brackets are not literal. Refused for the same reason.
var parenthesisGroup = regexp.MustCompile(`\([^()]*\|[^()]*\)`)

// fileTypeOf is the broad kind n8n reports beside a file's media type, empty
// for a type it names no kind for.
func fileTypeOf(mediaType string) string {
	mediaType = strings.ToLower(strings.TrimSpace(mediaType))
	switch {
	case strings.HasPrefix(mediaType, "application/json"):
		return "json"
	case strings.HasPrefix(mediaType, "text/html"):
		return "html"
	case strings.HasPrefix(mediaType, "image/"):
		return "image"
	case strings.HasPrefix(mediaType, "audio/"):
		return "audio"
	case strings.HasPrefix(mediaType, "video/"):
		return "video"
	case strings.HasPrefix(mediaType, "text/"), strings.HasPrefix(mediaType, "application/javascript"):
		return "text"
	case strings.HasPrefix(mediaType, "application/pdf"):
		return "pdf"
	}
	return ""
}

// compiledSelector is a selector split into folder segments: names as
// written, for the literal prefix the walk starts at, and the patterns each
// segment is matched with. ** stands for any number of folders.
type compiledSelector struct {
	raw      []string
	patterns []string
	// literal counts the leading segments that are plain names.
	literal   int
	recursive bool
}

// compileSelector splits a tenant-relative pattern. Consecutive ** collapse
// into one, which matches the same paths, and a selector longer than the
// segment bound is refused. With literal brackets, [ and ] are escaped so they
// match themselves; otherwise [!abc] is read as the negated class n8n's glob
// means, which path.Match spells [^abc].
func compileSelector(pattern string, literalBrackets bool) (compiledSelector, error) {
	split := strings.Split(pattern, "/")
	compiled := compiledSelector{raw: make([]string, 0, len(split)), patterns: make([]string, 0, len(split))}
	for _, segment := range split {
		if segment == "**" && len(compiled.raw) > 0 && compiled.raw[len(compiled.raw)-1] == "**" {
			continue
		}
		compiled.raw = append(compiled.raw, segment)
		if segment == "**" {
			compiled.patterns = append(compiled.patterns, segment)
			compiled.recursive = true
			continue
		}
		matcher := strings.ReplaceAll(segment, "[!", "[^")
		if literalBrackets {
			matcher = strings.NewReplacer("[", `\[`, "]", `\]`).Replace(segment)
		}
		if _, err := path.Match(matcher, ""); err != nil {
			return compiledSelector{}, fmt.Errorf("the selector segment %q is not a valid pattern", segment)
		}
		compiled.patterns = append(compiled.patterns, matcher)
	}
	if len(compiled.raw) > readWriteFileMaxSegments {
		return compiledSelector{}, fmt.Errorf("the selector has more than %d folder levels; shorten it", readWriteFileMaxSegments)
	}
	meta := "*?["
	if literalBrackets {
		meta = "*?"
	}
	for compiled.literal < len(compiled.raw) && compiled.raw[compiled.literal] != "**" &&
		!strings.ContainsAny(compiled.raw[compiled.literal], meta) {
		compiled.literal++
	}
	return compiled, nil
}

// matchFiles lists the regular files under the tenant's folder that a
// selector matches, sorted. The walk starts at the selector's literal prefix,
// goes through the folder's own fs.FS (so it is bounded by os.Root as well),
// never follows a link to a directory, checks the context at every entry and
// stops at a bound.
func matchFiles(ctx context.Context, folder *os.Root, selector compiledSelector) ([]string, error) {
	fsys := folder.FS()
	if selector.literal == len(selector.raw) {
		// A plain path: the one file, or nothing when it does not exist.
		name := strings.Join(selector.raw, "/")
		info, err := fs.Stat(fsys, name)
		switch {
		case errors.Is(err, fs.ErrNotExist):
			return nil, nil
		case err != nil:
			return nil, fmt.Errorf("/%s could not be read: %w", name, err)
		case !info.Mode().IsRegular():
			return nil, fmt.Errorf("/%s is not a regular file", name)
		}
		return []string{name}, nil
	}
	start := "."
	if selector.literal > 0 {
		start = strings.Join(selector.raw[:selector.literal], "/")
	}
	matches := make([]string, 0)
	visited := 0
	err := fs.WalkDir(fsys, start, func(current string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			if current == start && errors.Is(walkErr, fs.ErrNotExist) {
				return fs.SkipAll
			}
			return walkErr
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		visited++
		if visited > readWriteFileMaxVisited {
			return fmt.Errorf("the selector walks more than %d entries; narrow it", readWriteFileMaxVisited)
		}
		depth := 0
		if current != "." {
			depth = strings.Count(current, "/") + 1
		}
		if entry.IsDir() {
			if !selector.recursive && current != start && depth >= len(selector.patterns) {
				return fs.SkipDir
			}
			if depth >= readWriteFileMaxDepth {
				return fmt.Errorf("the selector walks folders more than %d levels deep; narrow it", readWriteFileMaxDepth)
			}
			return nil
		}
		if !entry.Type().IsRegular() && entry.Type()&fs.ModeSymlink == 0 {
			return nil
		}
		if !matchSegments(selector.patterns, strings.Split(current, "/")) {
			return nil
		}
		if entry.Type()&fs.ModeSymlink != 0 {
			// A link to a file is followed through os.Root, which refuses one
			// that leads out of the folder; a link to a directory is skipped.
			info, err := fs.Stat(fsys, current)
			if err != nil {
				return fmt.Errorf("/%s could not be read: %w", current, err)
			}
			if !info.Mode().IsRegular() {
				return nil
			}
		}
		if len(matches) >= readWriteFileMaxFiles {
			return fmt.Errorf("the selector matches more than %d files; narrow it", readWriteFileMaxFiles)
		}
		matches = append(matches, current)
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Strings(matches)
	return matches, nil
}

// matchSegments matches a path against pattern segments, ** standing for any
// number of folders, none included. It tracks which pattern positions the
// path so far can have reached, one name at a time, so a match costs at most
// patterns x names comparisons however many ** the pattern holds (a recursive
// matcher retries every split and is exponential in them).
func matchSegments(pattern, name []string) bool {
	reached := make([]bool, len(pattern)+1)
	next := make([]bool, len(pattern)+1)
	reached[0] = true
	skipStars(pattern, reached)
	for _, segment := range name {
		clear(next)
		alive := false
		for index, current := range pattern {
			if !reached[index] {
				continue
			}
			if current == "**" {
				// ** takes this folder and may take more.
				next[index] = true
				alive = true
			} else if matched, err := path.Match(current, segment); err == nil && matched {
				next[index+1] = true
				alive = true
			}
		}
		if !alive {
			return false
		}
		skipStars(pattern, next)
		reached, next = next, reached
	}
	return reached[len(pattern)]
}

// skipStars lets a reached ** match no folder at all: the position after it is
// reached too. Ascending order carries the step across a run of them.
func skipStars(pattern []string, reached []bool) {
	for index, current := range pattern {
		if reached[index] && current == "**" {
			reached[index+1] = true
		}
	}
}

// openBounded opens one file through the tenant's root, refusing it when it
// is larger than the bound. The binary store holds one that grows after that to
// the same bound.
func openBounded(folder *os.Root, name string, maxBytes int64) (opened *os.File, size int64, err error) {
	file, err := folder.OpenFile(name, os.O_RDONLY|openNonBlocking, 0)
	if err != nil {
		return nil, 0, fmt.Errorf("/%s could not be opened: %w", name, err)
	}
	defer func() {
		if err != nil {
			_ = file.Close()
		}
	}()
	info, err := file.Stat()
	if err != nil {
		return nil, 0, fmt.Errorf("/%s could not be read: %w", name, err)
	}
	if !info.Mode().IsRegular() {
		return nil, 0, fmt.Errorf("/%s is not a regular file", name)
	}
	if info.Size() > maxBytes {
		return nil, 0, fmt.Errorf("/%s is %d bytes, more than the %d this server reads (binary.max_bytes)", name, info.Size(), maxBytes)
	}
	return file, info.Size(), nil
}

// --- Write ---------------------------------------------------------------------

// refuseNamelessFile refuses a path whose file lost its name because an expression came to
// nothing: {{ $json.name }}.pdf is .pdf, invoice-{{ $json.name }}.pdf is invoice-.pdf, and
// /invoices/{{ $json.name }} is a file called invoices. Every item without a name would write
// over the one before. A folder that is not there only puts the file somewhere else.
func refuseNamelessFile(authored any, resolved string, context expression.Context) error {
	if !expression.IsExpression(authored) {
		return nil
	}
	template, _ := authored.(map[string]any)["value"].(string)
	runs, err := expression.Runs(template)
	if err != nil {
		return nil
	}
	all, inName := 0, 0
	for _, run := range runs {
		if run.IsExpression {
			all++
			inName++
		} else if strings.ContainsAny(run.Text, `/\`) {
			inName = 0
		}
	}
	slashed := strings.ReplaceAll(strings.TrimSpace(resolved), `\`, "/")
	// A null beside a text is written as "null".
	stem, _, _ := strings.Cut(slashed[strings.LastIndex(slashed, "/")+1:], ".")
	nameless := (stem == "" || stem == "null") && partIsEmpty(authored, context)
	if origins := originsIn(authored, context); !nameless && !cameToNothing(origins[all-inName:]) {
		return nil
	}
	return fmt.Errorf("an expression in File path and name came to nothing, which leaves %q for every item without a value. "+
		"Check the value before this step, for example with an If, or write in the expression what to use instead: {{ $json.name || $itemIndex }}", resolved)
}

func (executor ReadWriteFileExecutor) write(folder *os.Root, tenantID string, parameters map[string]any, item workflow.Item, store engine.BinaryStore) ([]workflow.Item, error) {
	rawName := textOf(parameters["fileName"])
	name, err := tenantPath(rawName)
	if err != nil {
		return nil, err
	}
	if name == "." {
		return nil, errors.New("the file path names the tenant's folder itself, not a file")
	}
	property := textValue(parameters["dataPropertyName"], "data")
	reference, found := item.Binary[property]
	if !found || reference.ID == "" {
		return nil, fmt.Errorf("the item has no binary field %q to write", property)
	}
	body, stored, err := store.Get(reference.ID)
	if err != nil {
		return nil, fmt.Errorf("binary field %q could not be read: %w", property, err)
	}
	defer body.Close()
	if stored.Size > executor.maxBytes {
		return nil, fmt.Errorf("binary field %q is larger than the %d bytes this server writes (binary.max_bytes)", property, executor.maxBytes)
	}
	// Read once before the file is touched, so that contents that cannot be read leave
	// it as it was.
	if _, err := io.Copy(io.Discard, body); err != nil {
		return nil, fmt.Errorf("binary field %q could not be read: %w", property, err)
	}
	contents, _, err := store.Get(reference.ID)
	if err != nil {
		return nil, fmt.Errorf("binary field %q could not be read: %w", property, err)
	}
	defer contents.Close()
	options, _ := parameters["options"].(map[string]any)
	appendTo := boolParameter(options["append"], false)

	if directory := path.Dir(name); directory != "." {
		if err := folder.MkdirAll(directory, 0o700); err != nil {
			return nil, fmt.Errorf("the folder for %q could not be created: %w", rawName, err)
		}
	}
	flags := os.O_WRONLY | os.O_CREATE | os.O_TRUNC
	if appendTo {
		flags = os.O_WRONLY | os.O_CREATE | os.O_APPEND
	}
	if appendTo {
		// Two appends to one file at once would each see the size before the
		// other's bytes and together pass the bound. The lock spans the size
		// check and the write: in this process by path, and across processes
		// by a lock on the file itself where the platform has one.
		unlock := lockAppend(executor.root, tenantID, name)
		defer unlock()
	}
	file, err := folder.OpenFile(name, flags|openNonBlocking, 0o600)
	if err != nil {
		return nil, fmt.Errorf("%q could not be opened for writing: %w", rawName, err)
	}
	// A command of the tenant's may have put something else there, such as a pipe.
	if info, err := file.Stat(); err != nil || !info.Mode().IsRegular() {
		_ = file.Close()
		return nil, fmt.Errorf("%q is not a regular file", rawName)
	}
	if appendTo {
		if err := lockFile(file); err != nil {
			_ = file.Close()
			return nil, fmt.Errorf("%q could not be locked for appending: %w", rawName, err)
		}
		// Bounded like a fresh file, so whatever this node writes it can
		// also read back.
		info, statErr := file.Stat()
		if statErr != nil {
			_ = file.Close()
			return nil, fmt.Errorf("%q could not be read: %w", rawName, statErr)
		}
		if info.Size()+stored.Size > executor.maxBytes {
			_ = file.Close()
			return nil, fmt.Errorf("appending to %q would make it larger than %d bytes (binary.max_bytes)", rawName, executor.maxBytes)
		}
	}
	_, writeErr := io.Copy(file, io.LimitReader(contents, executor.maxBytes))
	closeErr := file.Close()
	if writeErr != nil {
		return nil, fmt.Errorf("%q could not be written: %w", rawName, writeErr)
	}
	if closeErr != nil {
		return nil, fmt.Errorf("%q could not be written: %w", rawName, closeErr)
	}

	written := workflow.Item{JSON: cloneMap(item.JSON), Paired: clonePaired(item.Paired)}
	if written.JSON == nil {
		written.JSON = map[string]any{}
	}
	written.JSON["fileName"] = rawName
	if len(item.Binary) > 0 {
		written.Binary = item.Binary
	}
	return []workflow.Item{written}, nil
}

// appendLocks serialise appends in this process. A fixed set picked by a hash
// of the file's path, so no map grows with every file ever appended to; two
// files sharing a lock only wait for each other.
var appendLocks [64]sync.Mutex

func lockAppend(root, tenantID, name string) func() {
	hash := fnv.New32a()
	_, _ = hash.Write([]byte(root + "\x00" + tenantID + "\x00" + name))
	lock := &appendLocks[hash.Sum32()%uint32(len(appendLocks))]
	lock.Lock()
	return lock.Unlock
}
