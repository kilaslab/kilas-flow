package nodes

import (
	"archive/zip"
	"bytes"
	"cmp"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"mime"
	"path"
	"strings"

	"github.com/kilaslab/kilas-flow/internal/binary"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/expression"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/runmemory"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// The Compression node's server-owned binding and type.
const (
	CompressionExecutorID = "core.compression"
	CompressionNodeType   = "kilasflow.compression"
)

// The Compression node's operations and formats, as n8n names them.
const (
	CompressionCompress   = "compress"
	CompressionDecompress = "decompress"
	CompressionZip        = "zip"
	CompressionGzip       = "gzip"
)

// The limits that keep a hostile archive from filling the engine's memory: one
// file's inflated size, the whole archive's, and how many files it may hold.
const (
	compressionMaxFile    = 64 << 20
	compressionMaxTotal   = 128 << 20
	compressionMaxEntries = 1000
	compressionMaxInput   = 64 << 20
)

func compressionNode() node.Definition {
	compress := []node.VisibilityCondition{{Key: "operation", Equals: CompressionCompress}}
	return node.Definition{
		Type:        CompressionNodeType,
		Version:     workflow.V(1),
		DisplayName: "Compression",
		Description: "Compresses files into a ZIP archive or gzip files, or unpacks ZIP and gzip files, in the item's binary data.",
		Category:    "Transform",
		Group:       []node.NodeGroup{node.GroupTransform},
		Icon:        &node.NodeIcon{Light: "builtin:file-archive"},
		IconColor:   "#a16207",
		Subtitle:    "{{ $parameter.operation }}",
		Inputs:      mainInput(),
		Outputs:     mainOutput(),
		Parameters: []node.PropertyDefinition{
			{
				Key: "operation", Label: "Operation", Kind: node.PropertyOptions, Required: true, Default: CompressionDecompress,
				Options: []node.PropertyOption{
					{Label: "Compress", Value: CompressionCompress},
					{Label: "Decompress", Value: CompressionDecompress},
				},
			},
			{
				Key: "binaryPropertyName", Label: "Input binary field(s)", Kind: node.PropertyString, Default: "data",
				Description: "The binary field(s) on the item that hold the files. Several fields are separated by commas.",
			},
			{
				Key: "outputFormat", Label: "Output format", Kind: node.PropertyOptions, Default: CompressionZip, VisibleWhen: compress,
				Options: []node.PropertyOption{
					{Label: "Gzip", Value: CompressionGzip},
					{Label: "Zip", Value: CompressionZip},
				},
				Description: "Zip packs every input file into one archive. Gzip compresses each file on its own.",
			},
			{
				Key: "fileName", Label: "File name", Kind: node.PropertyString, Default: "", VisibleWhen: compress,
				Description: "The archive's file name when the format is zip. Empty names it data.zip.",
			},
			{
				Key: "binaryPropertyOutput", Label: "Put output file in field", Kind: node.PropertyString, Default: "data", VisibleWhen: compress,
				Description: "The binary field the zip archive is written to.",
			},
			{
				Key: "outputPrefix", Label: "Output prefix", Kind: node.PropertyString, Default: "file_",
				Description: "Decompress names each unpacked file's binary field this prefix plus a number from 0. Gzip compress does the same with its own output.",
			},
		},
		SharedSettings: sharedSettings(),
		ExecutorID:     CompressionExecutorID,
		Validate:       validateCompressionConfiguration,
	}
}

func validateCompressionConfiguration(n workflow.Node) error {
	if !expression.IsExpression(n.Parameters["operation"]) {
		switch operation := textValue(n.Parameters["operation"], CompressionDecompress); operation {
		case CompressionCompress, CompressionDecompress:
		default:
			return fmt.Errorf("operation must be compress or decompress, not %q", operation)
		}
	}
	if !expression.IsExpression(n.Parameters["outputFormat"]) {
		switch format := textValue(n.Parameters["outputFormat"], CompressionZip); format {
		case CompressionZip, CompressionGzip:
		default:
			return fmt.Errorf("output format must be zip or gzip, not %q", format)
		}
	}
	return nil
}

// compressionFile is one file bound for binary storage.
type compressionFile struct {
	name      string
	mediaType string
	contents  []byte
}

// compressionInput is a file that is packed or unpacked.
type compressionInput struct {
	name     string
	contents storedFile
}

// copyTo writes the whole file, from its start.
func (file compressionInput) copyTo(into io.Writer) error {
	_, err := io.Copy(into, io.NewSectionReader(file.contents, 0, file.contents.Size()))
	return err
}

func executeCompression(ctx context.Context, ir workflow.IRNode, input workflow.NodeInput, request engine.Request) (workflow.NodeOutput, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	items := input["main"]
	if len(items) == 0 {
		return workflow.NodeOutput{[]workflow.Item{}}, nil
	}
	if request.Binaries == nil {
		return nil, fmt.Errorf("node %q: binary storage is not configured on this install", ir.Name)
	}
	out := make([]workflow.Item, 0, len(items))
	for index, item := range items {
		parameters, err := expression.Resolve(ir.Parameters, expressionContext(item, input, request, index))
		if err != nil {
			return nil, fmt.Errorf("node %q: item %d: %w", ir.Name, request.ItemOffset+index+1, err)
		}
		built, err := compressItem(ctx, parameters, item, request.Binaries)
		if err != nil {
			return nil, fmt.Errorf("node %q: item %d: %w", ir.Name, request.ItemOffset+index+1, err)
		}
		out = append(out, built)
	}
	return workflow.NodeOutput{out}, nil
}

func compressItem(ctx context.Context, parameters map[string]any, item workflow.Item, store engine.BinaryStore) (workflow.Item, error) {
	names := compressionPropertyNames(parameters["binaryPropertyName"])
	files := make([]compressionInput, 0, len(names))
	defer func() {
		for _, file := range files {
			_ = file.contents.Close()
		}
	}()
	for _, name := range names {
		reference, found := item.Binary[name]
		if !found || reference.ID == "" {
			return workflow.Item{}, fmt.Errorf("the item has no binary field %q", name)
		}
		contents, meta, err := openStored(ctx, store, reference, compressionMaxInput)
		if errors.Is(err, errLargerThan) {
			return workflow.Item{}, fmt.Errorf("binary field %q is larger than %d bytes", name, compressionMaxInput)
		}
		if err != nil {
			return workflow.Item{}, fmt.Errorf("binary field %q could not be read: %w", name, err)
		}
		fileName := defaultFileName(meta.FileName, reference.FileName, name)
		files = append(files, compressionInput{name: fileName, contents: contents})
	}

	written := map[string]workflow.BinaryRef{}
	built := workflow.Item{JSON: cloneMap(item.JSON), Binary: written}
	if item.Paired != nil {
		paired := *item.Paired
		built.Paired = &paired
	}
	// Each file goes to the store as it is made, and none is in memory whole.
	put := func(property, name, mediaType string, write func(io.Writer) error) error {
		reference, err := putWritten(store, name, mediaType, write)
		written[property] = reference
		return err
	}
	var err error
	switch operation := textValue(parameters["operation"], CompressionDecompress); operation {
	case CompressionDecompress:
		err = decompressFiles(ctx, files, textValue(parameters["outputPrefix"], "file_"), put)
	case CompressionCompress:
		err = compressFiles(files, parameters, put)
	default:
		return workflow.Item{}, fmt.Errorf("operation must be compress or decompress, not %q", operation)
	}
	if err != nil {
		return workflow.Item{}, err
	}
	return built, nil
}

// putFile stores a file that write makes, under a binary field.
type putFile func(property, name, mediaType string, write func(io.Writer) error) error

func defaultFileName(candidates ...string) string {
	for _, candidate := range candidates {
		if strings.TrimSpace(candidate) != "" {
			return candidate
		}
	}
	return ""
}

// compressionPropertyNames splits the comma-separated input field list.
func compressionPropertyNames(raw any) []string {
	names := make([]string, 0)
	for _, part := range strings.Split(textValue(raw, "data"), ",") {
		if name := strings.TrimSpace(part); name != "" {
			names = append(names, name)
		}
	}
	if len(names) == 0 {
		names = append(names, "data")
	}
	return names
}

func compressFiles(files []compressionInput, parameters map[string]any, put putFile) error {
	format := textValue(parameters["outputFormat"], CompressionZip)
	switch format {
	case CompressionGzip:
		prefix := textValue(parameters["outputPrefix"], "file_")
		for index, file := range files {
			if err := put(fmt.Sprintf("%s%d", prefix, index), file.name+".gz", "application/gzip", func(packed io.Writer) error {
				writer := gzip.NewWriter(packed)
				// The gzip header carries Latin-1 text only; a name outside it is
				// left out of the header, and the output file keeps its own.
				if name := path.Base(file.name); isLatin1(name) {
					writer.Name = name
				}
				if err := file.copyTo(writer); err != nil {
					return err
				}
				return writer.Close()
			}); err != nil {
				return err
			}
		}
		return nil
	case CompressionZip:
		property := textValue(parameters["binaryPropertyOutput"], "data")
		return put(property, textValue(parameters["fileName"], "data.zip"), "application/zip", func(packed io.Writer) error {
			writer := zip.NewWriter(packed)
			seen := map[string]int{}
			for _, file := range files {
				entry, err := writer.Create(uniqueEntryName(path.Base(strings.ReplaceAll(file.name, `\`, "/")), seen))
				if err != nil {
					return err
				}
				if err := file.copyTo(entry); err != nil {
					return err
				}
			}
			return writer.Close()
		})
	default:
		return fmt.Errorf("output format must be zip or gzip, not %q", format)
	}
}

// uniqueEntryName keeps two files of one name apart inside an archive.
func uniqueEntryName(name string, seen map[string]int) string {
	if name == "" || name == "." {
		name = "file"
	}
	extension := path.Ext(name)
	entry := name
	for seen[entry] > 0 {
		seen[name]++
		entry = fmt.Sprintf("%s-%d%s", strings.TrimSuffix(name, extension), seen[name], extension)
	}
	// The name made may be the next file's own.
	seen[entry]++
	return entry
}

// decompressFiles unpacks each input as a ZIP archive or a gzip stream, told
// apart by the format's own first bytes rather than by what the file claims to
// be, and numbers the files across all inputs.
func decompressFiles(ctx context.Context, files []compressionInput, prefix string, put putFile) error {
	count, total := 0, int64(0)
	// unpack stores one unpacked file, of which no more than most bytes are read.
	unpack := func(from, name string, most int64, contents io.Reader) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if count++; count > compressionMaxEntries {
			return fmt.Errorf("the archive holds more than %d files", compressionMaxEntries)
		}
		return put(fmt.Sprintf("%s%d", prefix, count-1), name, mediaTypeByName(name), func(file io.Writer) error {
			most := min(most, compressionMaxFile)
			written, err := io.Copy(file, io.LimitReader(contents, min(most, compressionMaxTotal-total)+1))
			total += written
			switch {
			case err != nil:
				return fmt.Errorf("%s could not be unpacked: %w", from, err)
			case total > compressionMaxTotal:
				return fmt.Errorf("the unpacked files are larger than %d bytes together", compressionMaxTotal)
			case written > most:
				return fmt.Errorf("%s unpacks to more than %d bytes", from, most)
			}
			return nil
		})
	}
	memory := &stepMemory{ctx: ctx}
	for _, file := range files {
		head := make([]byte, 4)
		if _, err := file.contents.ReadAt(head, 0); err != nil && err != io.EOF {
			return fmt.Errorf("%s could not be read: %w", file.name, err)
		}
		switch {
		case bytes.HasPrefix(head, []byte("PK\x03\x04")) || bytes.HasPrefix(head, []byte("PK\x05\x06")):
			entries, err := zipEntries(memory, file, compressionMaxEntries-count, compressionMaxTotal-total)
			if err != nil {
				return err
			}
			for _, entry := range entries {
				opened, err := entry.Open()
				if err != nil {
					return fmt.Errorf("%s could not be opened: %w", entry.Name, err)
				}
				// The entry's directory is dropped: the name only labels the
				// binary field's file, and a path in it would be read as one.
				err = unpack(entry.Name, path.Base(strings.ReplaceAll(entry.Name, `\`, "/")), int64(entry.UncompressedSize64), opened)
				_ = opened.Close()
				if err != nil {
					return err
				}
			}
			memory.letGo(memory.held)
		case bytes.HasPrefix(head, []byte{0x1f, 0x8b}):
			reader, err := gzip.NewReader(io.NewSectionReader(file.contents, 0, file.contents.Size()))
			if err != nil {
				return fmt.Errorf("%s is not a readable gzip file: %w", file.name, err)
			}
			name := strings.TrimSuffix(path.Base(file.name), ".gz")
			if reader.Name != "" {
				name = path.Base(reader.Name)
			}
			if err := unpack(file.name, name, compressionMaxFile, reader); err != nil {
				return err
			}
		default:
			return fmt.Errorf("%s is neither a ZIP archive nor a gzip file", file.name)
		}
	}
	return nil
}

// zipEntries are the files in an archive. What the archive says of them is checked
// before the first is unpacked, and that they keep to it while they are.
func zipEntries(memory *stepMemory, file compressionInput, most int, room int64) ([]*zip.File, error) {
	var reader *zip.Reader
	err := memory.holding(func() (err error) {
		directory := &zipDirectory{ReaderAt: file.contents, take: memory.take}
		reader, err = zip.NewReader(directory, file.contents.Size())
		directory.read = true
		return err
	})
	if runmemory.Refused(err) {
		return nil, fmt.Errorf("the list of files in %s: %w", file.name, err)
	}
	if err != nil {
		return nil, fmt.Errorf("%s is not a readable ZIP archive: %w", file.name, err)
	}
	entries := make([]*zip.File, 0, min(len(reader.File), most))
	for _, entry := range reader.File {
		if entry.FileInfo().IsDir() {
			continue
		}
		if len(entries) == most {
			return nil, fmt.Errorf("the archive holds more than %d files", compressionMaxEntries)
		}
		if entry.Flags&1 != 0 {
			return nil, fmt.Errorf("%s in %s is protected with a password, and this step can't open such files", entry.Name, file.name)
		}
		if entry.UncompressedSize64 > compressionMaxFile {
			return nil, fmt.Errorf("%s unpacks to more than %d bytes", entry.Name, compressionMaxFile)
		}
		if room -= int64(entry.UncompressedSize64); room < 0 {
			return nil, fmt.Errorf("the unpacked files are larger than %d bytes together", compressionMaxTotal)
		}
		entries = append(entries, entry)
	}
	return entries, nil
}

// zipDirectory is an archive whose list of files is being read, which takes several
// times its length and has no limit. It asks for that as the list is read.
type zipDirectory struct {
	io.ReaderAt
	take func(bytes int64) error
	read bool
}

func (directory *zipDirectory) ReadAt(into []byte, from int64) (int, error) {
	if !directory.read {
		if err := directory.take(5 * int64(len(into))); err != nil {
			return 0, err
		}
	}
	return directory.ReaderAt.ReadAt(into, from)
}

func mediaTypeByName(name string) string {
	if found := mime.TypeByExtension(strings.ToLower(path.Ext(name))); found != "" {
		return found
	}
	return cmp.Or(binary.TypeByName(name), "application/octet-stream")
}

func isLatin1(text string) bool {
	for _, character := range text {
		if character > 0xFF {
			return false
		}
	}
	return true
}
