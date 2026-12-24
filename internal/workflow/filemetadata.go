package workflow

import (
	"path"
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

// FilesOf is FileMetadata for each of a list's items, or nil when none of them
// has a file, which is what most lists are.
func FilesOf(items []Item) []map[string]any {
	var files []map[string]any
	for index, item := range items {
		if metadata := item.FileMetadata(); metadata != nil {
			if files == nil {
				files = make([]map[string]any, len(items))
			}
			files[index] = metadata
		}
	}
	return files
}
