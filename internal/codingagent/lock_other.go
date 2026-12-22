//go:build !unix

package codingagent

import "context"

func lockFile(context.Context, string) (func(), error) { return nil, errNoSupervisor }
