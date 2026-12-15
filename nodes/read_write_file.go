package nodes

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path"
	"regexp"
	"sort"
	"strings"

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
	ReadWriteFileReadOptionKeys  = []string{"fileExtension", "fileName", "mimeType", "dataPropertyName"}
	ReadWriteFileWriteOptionKeys = []string{"append"}
)

// The bounds of one read: how many files a selector may match, and how many
// bytes they may hold together, for one input item. A single file is bounded
// by binary.max_bytes. The walk bound stops a selector like /**/*.csv from
// listing a huge tree before it has matched anything.
const (
	readWriteFileMaxFiles   = 1000
	readWriteFileMaxTotal   = 256 << 20
	readWriteFileMaxVisited = 20000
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
					{Label: "Read File(s) From Disk", Value: ReadWriteFileRead},
					{Label: "Write File to Disk", Value: ReadWriteFileWrite},
				},
				Description: "Every path is inside this tenant's folder: a leading / means that folder, never the server's own root.",
			},
			{
				Key: "fileSelector", Label: "File(s) Selector", Kind: node.PropertyString, VisibleWhen: read,
				Description: "For example /data/*.csv. A file path, or a pattern: * and ? match within one folder, [abc] matches one of the characters, and ** matches any number of folders. Each matching file becomes an item.",
			},
			{
				Key: "fileName", Label: "File Path and Name", Kind: node.PropertyString, VisibleWhen: write,
				Description: "For example /data/report.csv: where the file is written. Missing folders are created.",
			},
			{
				Key: "dataPropertyName", Label: "Input Binary Field", Kind: node.PropertyString, Default: "data", VisibleWhen: write,
				Description: "The binary field on the item that holds the file to write.",
			},
			{
				Key: "options", Label: "Options", Kind: node.PropertyCollection,
				Fields: []node.PropertyDefinition{
					{Key: "fileExtension", Label: "File Extension", Kind: node.PropertyString, VisibleWhen: read,
						Description: "Report this extension instead of the one in the file's name."},
					{Key: "fileName", Label: "File Name", Kind: node.PropertyString, VisibleWhen: read,
						Description: "Name the file this instead of its name on disk."},
					{Key: "mimeType", Label: "MIME Type", Kind: node.PropertyString, VisibleWhen: read,
						Description: "The file's media type. Empty detects it from the name and the bytes."},
					{Key: "dataPropertyName", Label: "Put Output File in Field", Kind: node.PropertyString, Default: "data", VisibleWhen: read,
						Description: "The binary field each file is read into."},
					{Key: "append", Label: "Append", Kind: node.PropertyBoolean, Default: false, VisibleWhen: write,
						Description: "Add to the end of an existing file instead of replacing it."},
				},
			},
		},
		SharedSettings: sharedSettings(),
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
		parameters, err := expression.Resolve(ir.Parameters, expressionContext(item, input, request, index))
		if err != nil {
			return nil, fmt.Errorf("node %q: %w", ir.Name, err)
		}
		var produced []workflow.Item
		switch operation := textValue(parameters["operation"], ReadWriteFileRead); operation {
		case ReadWriteFileRead:
			produced, err = executor.read(ctx, folder, parameters, item, request.Binaries)
		case ReadWriteFileWrite:
			produced, err = executor.write(folder, parameters, item, request.Binaries)
		default:
			err = fmt.Errorf("operation must be read or write, not %q", operation)
		}
		if err != nil {
			return nil, fmt.Errorf("node %q: item %d: %w", ir.Name, index+1, err)
		}
		out = append(out, produced...)
	}
	return workflow.NodeOutput{out}, nil
}

// tenantFolder opens <root>/<tenant> as an os.Root, creating it on first use.
//
// os.Root is the boundary: every open below it refuses a path that climbs out
// with .., an absolute path, and a symbolic link whose target is outside,
// checked by the kernel walk rather than by inspecting the string. The folder
// itself is opened through the root too, so a tenant folder replaced by a
// link to another tenant's is refused as well.
func (executor ReadWriteFileExecutor) tenantFolder(tenantID string) (*os.Root, error) {
	tenantID = strings.TrimSpace(tenantID)
	if !readWriteFileTenant.MatchString(tenantID) {
		return nil, errors.New("file access needs a tenant, and this run has none")
	}
	if err := os.MkdirAll(executor.root, 0o700); err != nil {
		return nil, fmt.Errorf("files.root could not be created: %w", err)
	}
	base, err := os.OpenRoot(executor.root)
	if err != nil {
		return nil, fmt.Errorf("files.root could not be opened: %w", err)
	}
	defer base.Close()
	if err := base.Mkdir(tenantID, 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
		return nil, fmt.Errorf("the tenant's folder could not be created: %w", err)
	}
	folder, err := base.OpenRoot(tenantID)
	if err != nil {
		return nil, fmt.Errorf("the tenant's folder could not be opened: %w", err)
	}
	return folder, nil
}

// tenantPath turns a path as a workflow wrote it into one relative to the
// tenant's folder. A leading slash (or several) names the folder itself, the
// way n8n's templates name /data or /home/node/.n8n; a backslash is read as a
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
	matches, err := matchFiles(ctx, folder, pattern)
	if err != nil {
		return nil, err
	}
	options, _ := parameters["options"].(map[string]any)
	property := textValue(options["dataPropertyName"], "data")
	out := make([]workflow.Item, 0, len(matches))
	var total int64
	for _, match := range matches {
		contents, err := readBounded(folder, match, executor.maxBytes)
		if err != nil {
			return nil, err
		}
		total += int64(len(contents))
		if total > readWriteFileMaxTotal {
			return nil, fmt.Errorf("the files %q matches hold more than %d bytes together; narrow the selector", selector, readWriteFileMaxTotal)
		}
		fileName := textValue(options["fileName"], path.Base(match))
		mediaType := strings.TrimSpace(textOf(options["mimeType"]))
		if mediaType == "" {
			mediaType = mediaTypeByName(fileName)
			if mediaType == "application/octet-stream" && len(contents) > 0 {
				mediaType = http.DetectContentType(contents)
			}
		}
		extension := textValue(options["fileExtension"], strings.TrimPrefix(path.Ext(fileName), "."))
		reference, err := store.Put(fileName, mediaType, bytes.NewReader(contents))
		if err != nil {
			return nil, fmt.Errorf("store /%s: %w", match, err)
		}
		out = append(out, workflow.Item{
			JSON: map[string]any{
				"fileName":      fileName,
				"directory":     "/" + strings.TrimPrefix(path.Dir("/"+match), "/"),
				"fileExtension": extension,
				"mimeType":      mediaType,
				"fileSize":      float64(len(contents)),
			},
			Binary: map[string]workflow.BinaryRef{property: reference},
			Paired: clonePaired(item.Paired),
		})
	}
	return out, nil
}

// braceAlternatives is a {a,b} group, which a glob library would expand and
// this matcher would read literally. Refused rather than matched wrongly.
var braceAlternatives = regexp.MustCompile(`\{[^{}]*,[^{}]*\}`)

// hasGlobMeta reports whether a path segment is a pattern rather than a name.
func hasGlobMeta(segment string) bool {
	return strings.ContainsAny(segment, "*?[")
}

// matchFiles lists the regular files under the tenant's folder that a
// pattern matches, sorted. The walk starts at the pattern's literal prefix,
// goes through the folder's own fs.FS (so it is bounded by os.Root as well),
// never follows a link to a directory, and stops at a bound.
func matchFiles(ctx context.Context, folder *os.Root, pattern string) ([]string, error) {
	segments := strings.Split(pattern, "/")
	for _, segment := range segments {
		if segment != "**" {
			if _, err := path.Match(segment, ""); err != nil {
				return nil, fmt.Errorf("the selector segment %q is not a valid pattern", segment)
			}
		}
	}
	literal := 0
	for literal < len(segments) && !hasGlobMeta(segments[literal]) && segments[literal] != "**" {
		literal++
	}
	fsys := folder.FS()
	if literal == len(segments) {
		// A plain path: the one file, or nothing when it does not exist.
		info, err := fs.Stat(fsys, pattern)
		switch {
		case errors.Is(err, fs.ErrNotExist):
			return nil, nil
		case err != nil:
			return nil, fmt.Errorf("/%s could not be read: %w", pattern, err)
		case !info.Mode().IsRegular():
			return nil, fmt.Errorf("/%s is not a regular file", pattern)
		}
		return []string{pattern}, nil
	}
	start := "."
	if literal > 0 {
		start = strings.Join(segments[:literal], "/")
	}
	recursive := containsString(segments[literal:], "**")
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
			if !recursive && current != start && depth >= len(segments) {
				return fs.SkipDir
			}
			return nil
		}
		if !entry.Type().IsRegular() && entry.Type()&fs.ModeSymlink == 0 {
			return nil
		}
		if !matchSegments(segments, strings.Split(current, "/")) {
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
// number of folders, none included.
func matchSegments(pattern, name []string) bool {
	if len(pattern) == 0 {
		return len(name) == 0
	}
	if pattern[0] == "**" {
		for skip := 0; skip <= len(name); skip++ {
			if matchSegments(pattern[1:], name[skip:]) {
				return true
			}
		}
		return false
	}
	if len(name) == 0 {
		return false
	}
	matched, err := path.Match(pattern[0], name[0])
	if err != nil || !matched {
		return false
	}
	return matchSegments(pattern[1:], name[1:])
}

// readBounded reads one file through the tenant's root, refusing it when it
// is larger than the bound rather than cutting it short.
func readBounded(folder *os.Root, name string, maxBytes int64) ([]byte, error) {
	file, err := folder.Open(name)
	if err != nil {
		return nil, fmt.Errorf("/%s could not be opened: %w", name, err)
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return nil, fmt.Errorf("/%s could not be read: %w", name, err)
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("/%s is not a regular file", name)
	}
	if info.Size() > maxBytes {
		return nil, fmt.Errorf("/%s is %d bytes, more than the %d this server reads (binary.max_bytes)", name, info.Size(), maxBytes)
	}
	contents, err := io.ReadAll(io.LimitReader(file, maxBytes+1))
	if err != nil {
		return nil, fmt.Errorf("/%s could not be read: %w", name, err)
	}
	if int64(len(contents)) > maxBytes {
		return nil, fmt.Errorf("/%s grew past the %d bytes this server reads (binary.max_bytes)", name, maxBytes)
	}
	return contents, nil
}

// --- Write ---------------------------------------------------------------------

func (executor ReadWriteFileExecutor) write(folder *os.Root, parameters map[string]any, item workflow.Item, store engine.BinaryStore) ([]workflow.Item, error) {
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
	body, _, err := store.Get(reference.ID)
	if err != nil {
		return nil, fmt.Errorf("binary field %q could not be read: %w", property, err)
	}
	contents, readErr := io.ReadAll(io.LimitReader(body, executor.maxBytes+1))
	_ = body.Close()
	if readErr != nil {
		return nil, fmt.Errorf("binary field %q could not be read: %w", property, readErr)
	}
	if int64(len(contents)) > executor.maxBytes {
		return nil, fmt.Errorf("binary field %q is larger than the %d bytes this server writes (binary.max_bytes)", property, executor.maxBytes)
	}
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
	file, err := folder.OpenFile(name, flags, 0o600)
	if err != nil {
		return nil, fmt.Errorf("%q could not be opened for writing: %w", rawName, err)
	}
	if appendTo {
		// Bounded like a fresh file, so whatever this node writes it can
		// also read back.
		info, statErr := file.Stat()
		if statErr != nil {
			_ = file.Close()
			return nil, fmt.Errorf("%q could not be read: %w", rawName, statErr)
		}
		if info.Size()+int64(len(contents)) > executor.maxBytes {
			_ = file.Close()
			return nil, fmt.Errorf("appending to %q would make it larger than %d bytes (binary.max_bytes)", rawName, executor.maxBytes)
		}
	}
	_, writeErr := file.Write(contents)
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
		written.Binary = make(map[string]workflow.BinaryRef, len(item.Binary))
		for key, value := range item.Binary {
			written.Binary[key] = value
		}
	}
	return []workflow.Item{written}, nil
}
