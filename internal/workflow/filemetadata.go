package workflow

import (
	"encoding/json"
	"path"
	"slices"
	"strings"
)

// FileMetadata is what an expression reads of an item's files, `$binary` and
// `.binary`: each file's name, extension, type and size under its property, in
// the Code node's words, which are n8n's. Nil for an item with no file.
//
// It has neither the bytes nor the file's ID. The ID is what the stored file is
// found by, and a value an expression makes can go anywhere.
func (item Item) FileMetadata() map[string]any {
	if len(item.Binary) == 0 {
		return nil
	}
	files := make(map[string]any, len(item.Binary))
	for property, reference := range item.Binary {
		file := map[string]any{"fileSize": float64(reference.Size)}
		// A name or type that is not known is absent, not an empty text.
		for key, value := range map[string]string{
			"fileName":      reference.FileName,
			"fileExtension": strings.TrimPrefix(path.Ext(reference.FileName), "."),
			"mimeType":      reference.MediaType,
		} {
			if value != "" {
				file[key] = value
			}
		}
		files[property] = file
	}
	return files
}

// ItemFiles is an item's FileMetadata, made when it is read: a list of items with a file
// each has thousands of them, and hardly any expression reads one.
type ItemFiles struct {
	files map[string]BinaryRef
	// made is what a checkpoint had.
	made map[string]any
}

// Files is what an expression reads of the item's files.
func (item Item) Files() ItemFiles { return ItemFiles{files: item.Binary} }

// IsZero reports whether the item has no file.
func (files ItemFiles) IsZero() bool { return len(files.files) == 0 && len(files.made) == 0 }

// Metadata is the item's FileMetadata.
func (files ItemFiles) Metadata() map[string]any {
	if files.made != nil {
		return files.made
	}
	return Item{Binary: files.files}.FileMetadata()
}

func (files ItemFiles) MarshalJSON() ([]byte, error) { return json.Marshal(files.Metadata()) }

func (files *ItemFiles) UnmarshalJSON(text []byte) error {
	*files = ItemFiles{}
	return json.Unmarshal(text, &files.made)
}

// FilesOf is Files for each of a list's items, or nil when none of them has a file, which
// is what most lists are.
func FilesOf(items []Item) []ItemFiles {
	first := slices.IndexFunc(items, func(item Item) bool { return len(item.Binary) > 0 })
	if first < 0 {
		return nil
	}
	files := make([]ItemFiles, len(items))
	for index := first; index < len(items); index++ {
		files[index] = items[index].Files()
	}
	return files
}
