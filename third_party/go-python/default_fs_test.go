package python

import "github.com/goccy/go-python/fs"

func init() { DefaultFS = fs.NewStdlibMemFS }
