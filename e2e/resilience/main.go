// Command resilience proves that an installation survives what operators do to
// it and what happens to them: an upgrade from the last release, a way back,
// days of load, and processes and databases that die. See README.md.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "resilience:", err)
		os.Exit(1)
	}
}

func run() error {
	if len(os.Args) < 2 {
		return errors.New("name what to run: upgrade, faults or soak")
	}
	flags := flag.NewFlagSet(os.Args[1], flag.ExitOnError)
	var (
		oldBinary = flags.String("old", "", "upgrade: the 0.1.0 binary")
		binary    = flags.String("bin", "bin/kilasflow", "the binary under test")
		driver    = flags.String("driver", "sqlite", "sqlite or postgres")
		split     = flags.Bool("split", false, "one API process beside two workers (postgres)")
		kill      = flags.Bool("kill", false, "upgrade: end the old release with SIGKILL")
		rows      = flags.Int("rows", 2000, "upgrade: rows in each tenant's data table")
		sdk       = flags.String("sdk", "", "upgrade: directory with @kilaslab/flow-sdk@0.1.0 installed")
		pictures  = flags.String("pictures", "", "upgrade: take screenshots before and after into this directory (needs Playwright in e2e)")
		duration  = flags.Duration("duration", time.Hour, "soak: how long the load lasts")
		rate      = flags.Float64("rate", 1, "soak: scales the load; 1 is about 11 requests a second")
		runs      = flags.Int("max-concurrent", 0, "soak: execution.max_concurrent; 0 leaves it unset, and then runs that wait for a service do not count")
		only      = flags.String("only", "", "faults: run the scenarios whose name contains this")
		admin     = flags.String("admin-dsn", os.Getenv("KILASFLOW_RESILIENCE_ADMIN_DSN"), "postgres:// URL of a throwaway server, with CREATEDB")
		pgBin     = flags.String("pg-bin", "", "directory of pg_dump, psql, initdb and pg_ctl; empty takes the first two from PATH")
		out       = flags.String("out", "e2e/resilience/results", "where the results go")
		workDir   = flags.String("work-dir", "", "where the installations live; empty is a temporary directory")
	)
	if err := flags.Parse(os.Args[2:]); err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if *driver == "postgres" && *admin == "" {
		return errors.New("postgres needs -admin-dsn or KILASFLOW_RESILIENCE_ADMIN_DSN")
	}
	if *split && *driver != "postgres" {
		return errors.New("-split needs -driver postgres: SQLite is one process")
	}
	bin, err := filepath.Abs(*binary)
	if err != nil {
		return err
	}
	if *workDir == "" {
		if *workDir, err = os.MkdirTemp("", "kilasflow-resilience-"); err != nil {
			return err
		}
	}
	fmt.Printf("installations and logs: %s\n", *workDir)
	server := &postgresAdmin{DSN: *admin, Bin: *pgBin}

	var report *Report
	switch flags.Name() {
	case "upgrade":
		old, absErr := filepath.Abs(*oldBinary)
		if absErr != nil || *oldBinary == "" {
			return errors.New("upgrade needs -old, a 0.1.0 binary")
		}
		report, err = runUpgrade(ctx, upgradeOptions{
			Old: old, New: bin, Driver: *driver, Split: *split, Kill: *kill,
			WorkDir: *workDir, Rows: *rows, SDK: *sdk, Admin: server, Pictures: *pictures,
		})
	case "faults":
		return runFaults(ctx, faultOptions{Binary: bin, PGBin: *pgBin, WorkDir: *workDir}, *only, *out)
	case "soak":
		report, err = runSoak(ctx, soakOptions{
			Binary: bin, Driver: *driver, Split: *split, Duration: *duration, Rate: *rate, MaxConcurrent: *runs,
			WorkDir: *workDir, Out: *out, Admin: server,
		})
	default:
		return fmt.Errorf("unknown command %q", flags.Name())
	}
	if report != nil {
		err = errors.Join(err, report.save(*out))
		if failed := report.failed(); failed > 0 {
			err = errors.Join(err, fmt.Errorf("%s: %d of %d checks failed", report.Scenario, failed, len(report.Checks)))
		}
	}
	return err
}

// runFaults runs the scenarios one after another and reports all of them,
// whatever fails.
func runFaults(ctx context.Context, options faultOptions, only, out string) error {
	var errs []error
	ran := 0
	for _, scenario := range scenarios() {
		if !strings.Contains(scenario.name, only) {
			continue
		}
		if scenario.root && os.Getuid() != 0 {
			fmt.Printf("\n== fault-%s: skipped, it needs root\n", scenario.name)
			continue
		}
		// What the build and the scenario before left for the disk keeps it busy for
		// seconds, and every run that this one times would wait for it.
		syscall.Sync()
		ran++
		report, err := runFault(ctx, options, scenario)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", scenario.name, err))
			continue
		}
		errs = append(errs, report.save(out))
		if failed := report.failed(); failed > 0 {
			errs = append(errs, fmt.Errorf("%s: %d of %d checks failed", scenario.name, failed, len(report.Checks)))
		}
	}
	if ran == 0 {
		return fmt.Errorf("no scenario named %q could run", only)
	}
	return errors.Join(errs...)
}
