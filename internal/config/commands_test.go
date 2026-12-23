package config

import (
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestCommandsAreOnlyThereWithSignInUnlessTheOperatorSaysOtherwise(t *testing.T) {
	cfg := Default()
	if cfg.Commands.Mode != CommandsAuto || !cfg.CommandsRun() {
		t.Errorf("mode = %q, want auto", cfg.Commands.Mode)
	}
	if cfg.Commands.Timeout != 30*time.Minute || cfg.Commands.MaxOutputBytes != 1<<20 || cfg.Commands.MaxMemoryMB != 2048 ||
		cfg.Commands.MaxProcesses != 256 || cfg.Commands.MaxConcurrent != 4 || len(cfg.Commands.Variables) != 0 || len(cfg.Nodes.Grant) != 0 {
		t.Errorf("defaults = %+v", cfg.Commands)
	}
	if err := cfg.Validate(); err != nil {
		t.Errorf("the defaults are refused: %v", err)
	}
	t.Setenv("KILASFLOW_COMMANDS_MODE", "off")
	t.Setenv("KILASFLOW_COMMANDS_VARIABLES", "HTTPS_PROXY,FONTCONFIG_PATH")
	t.Setenv("KILASFLOW_NODES_GRANT", "kilasflow.executeCommand=acme")
	loaded, err := Load(filepath.Join(t.TempDir(), "none.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if loaded.CommandsRun() || len(loaded.Commands.Variables) != 2 || len(loaded.Nodes.Grant) != 1 {
		t.Errorf("loaded = %+v, %+v", loaded.Commands, loaded.Nodes)
	}
}

func TestCommandSettingsThatCannotWorkRefuseTheBoot(t *testing.T) {
	for name, test := range map[string]struct {
		change func(*Config)
		want   string
	}{
		"an unknown mode":          {func(c *Config) { c.Commands.Mode = "yes" }, "commands.mode"},
		"no folder":                {func(c *Config) { c.Commands.Root = " " }, "commands.root"},
		"no time":                  {func(c *Config) { c.Commands.Timeout = 0 }, "commands.timeout"},
		"no output":                {func(c *Config) { c.Commands.MaxOutputBytes = 0 }, "commands.max_output_bytes"},
		"no processes":             {func(c *Config) { c.Commands.MaxProcesses = 0 }, "commands.max_processes"},
		"no places":                {func(c *Config) { c.Commands.MaxConcurrent = 0 }, "commands.max_concurrent"},
		"negative memory":          {func(c *Config) { c.Commands.MaxMemoryMB = -1 }, "commands.max_memory_mb"},
		"the encryption key":       {func(c *Config) { c.Commands.Variables = []string{"KILASFLOW_ENCRYPTION_KEY"} }, "commands.variables"},
		"a key under another name": {func(c *Config) { c.Security.EncryptionKeyEnv, c.Commands.Variables = "MY_KEY", []string{"MY_KEY"} }, "commands.variables"},
		"the owner's sign-in":      {func(c *Config) { c.Commands.Variables = []string{"CLAUDE_CODE_OAUTH_TOKEN"} }, "commands.variables"},
		"no variable's name":       {func(c *Config) { c.Commands.Variables = []string{"A=B"} }, "commands.variables"},
		"a grant to everybody":     {func(c *Config) { c.Nodes.Grant = []string{"kilasflow.executeCommand"} }, "nodes.grant[0]"},
		"a grant to nobody":        {func(c *Config) { c.Nodes.Grant = []string{"kilasflow.executeCommand="} }, "nodes.grant[0]"},
		"files over the folder":    {func(c *Config) { c.Files.Root = c.Commands.Root }, "commands.root"},
	} {
		cfg := Default()
		test.change(&cfg)
		if err := cfg.Validate(); err == nil || !strings.Contains(err.Error(), test.want) {
			t.Errorf("%s: error = %v, want %q named", name, err, test.want)
		}
	}
	// What is off is checked for its mode alone.
	cfg := Default()
	cfg.Commands = Commands{Mode: CommandsOff}
	if err := cfg.Validate(); err != nil {
		t.Errorf("a section that is off refused the boot: %v", err)
	}
}
