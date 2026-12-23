//go:build !unix

package jsworker

import "io"

func polled(in io.Reader) io.Reader { return in }
