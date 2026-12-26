package main

import (
	"bytes"
	"flag"
	"io"
	"log/slog"
	"os"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/config"
)

func TestTheBootLoggerWritesTheSameTextLinesAsTheConfiguredOne(t *testing.T) {
	// A configuration warning is raised before newLogger runs. It used to go
	// through slog's built-in default, `2026/09/26 23:45:59 WARN ...` on
	// stderr, while every line after it read `time=... level=...` on stdout,
	// so the one line saying a setting was ignored was the line a collector
	// parsed differently or missed.
	previous := slog.Default()
	t.Cleanup(func() { slog.SetDefault(previous) })

	var out bytes.Buffer
	installBootLogger(&out)
	slog.Warn("configuration key matches nothing and was ignored", "key", "outbound.allowed_private_endpoint")

	line := strings.TrimSpace(out.String())
	if !strings.HasPrefix(line, "time=") || !strings.Contains(line, "level=WARN") {
		t.Fatalf("boot warning = %q, want the text handler's time=... level=WARN form", line)
	}
	if !strings.Contains(line, "key=outbound.allowed_private_endpoint") {
		t.Errorf("boot warning = %q, want its attributes", line)
	}
}

func TestALogLevelThatIsNoneIsSaid(t *testing.T) {
	previous, stdout := slog.Default(), os.Stdout
	t.Cleanup(func() { slog.SetDefault(previous); os.Stdout = stdout })

	for level, warned := range map[string]bool{"": false, "debug": false, "WARN": false, "error": false, "verbose": true} {
		reader, writer, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		os.Stdout = writer
		newLogger(config.Log{Level: level})
		os.Stdout = stdout
		_ = writer.Close()
		said, err := io.ReadAll(reader)
		if err != nil {
			t.Fatal(err)
		}
		if got := strings.Contains(string(said), "log.level is not a level") && strings.Contains(string(said), "level="+level); got != warned {
			t.Errorf("log.level %q: the log says %q, want a warning: %v", level, said, warned)
		}
	}
}

// The commands of the binary have a help of their own, and -help says so.
func TestTheServersHelpNamesTheCommandsHelp(t *testing.T) {
	flags := flag.NewFlagSet("kilasflow", flag.ContinueOnError)
	flags.String("config", "config.yaml", "path to the configuration file")
	var out bytes.Buffer
	flags.SetOutput(&out)
	serverUsage(flags)
	for _, want := range []string{"kilasflow help", "-config"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("the help is %q, want it to name %q", out.String(), want)
		}
	}
}
