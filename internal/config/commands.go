package config

import (
	"errors"
	"fmt"
	"reflect"
	"regexp"
	"strings"
)

// The values of commands.mode.
const (
	CommandsAuto = "auto"
	CommandsOn   = "on"
	CommandsOff  = "off"
)

// CommandsRun reports whether this deployment runs commands at all. Under auto
// whether it does today depends on sign-in, which this section does not know.
func (c Config) CommandsRun() bool { return c.Commands.Mode != CommandsOff }

var environmentName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

func (c Config) validateCommands() error {
	commands := c.Commands
	switch commands.Mode {
	case CommandsAuto, CommandsOn:
	case CommandsOff:
		return nil
	default:
		return fmt.Errorf("commands.mode %q is not one of auto, on, off", commands.Mode)
	}
	if strings.TrimSpace(commands.Root) == "" {
		return errors.New("commands.root must name a folder")
	}
	for _, bound := range []struct {
		key string
		ok  bool
	}{
		{"timeout", commands.Timeout > 0},
		{"max_output_bytes", commands.MaxOutputBytes > 0},
		{"max_processes", commands.MaxProcesses > 0},
		{"max_concurrent", commands.MaxConcurrent > 0},
	} {
		if !bound.ok {
			return fmt.Errorf("commands.%s must be positive", bound.key)
		}
	}
	if commands.MaxMemoryMB < 0 {
		return errors.New("commands.max_memory_mb cannot be negative; 0 sets no limit")
	}
	secrets := map[string]bool{}
	collectNamedVariables(reflect.ValueOf(c), secrets)
	for _, name := range commands.Variables {
		switch {
		case !environmentName.MatchString(name):
			return fmt.Errorf("commands.variables holds %q, which is no variable's name", name)
		case strings.HasPrefix(strings.ToUpper(name), "KILASFLOW_") || secrets[name] || name == "CLAUDE_CODE_OAUTH_TOKEN":
			return fmt.Errorf("commands.variables holds %q, which is the server's own; a command never gets it", name)
		}
	}
	return nil
}
