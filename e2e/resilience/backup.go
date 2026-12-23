package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/jackc/pgx/v5"
)

// databasePrefix marks every database this tool creates; it drops no other.
const databasePrefix = "kf_resilience_"

// postgresAdmin creates and drops scenario databases on a throwaway server.
type postgresAdmin struct {
	DSN string
	Bin string // directory of pg_dump and psql, "" for PATH
}

func (admin *postgresAdmin) database(name string) string {
	return databasePrefix + strings.ReplaceAll(name, "-", "_")
}

func (admin *postgresAdmin) dsn(name string) (string, error) {
	parsed, err := url.Parse(admin.DSN)
	if err != nil || !strings.HasPrefix(parsed.Scheme, "postgres") {
		return "", errors.New("the admin DSN must be a postgres:// URL")
	}
	parsed.Path = "/" + admin.database(name)
	return parsed.String(), nil
}

func (admin *postgresAdmin) execute(ctx context.Context, statements ...string) error {
	conn, err := pgx.Connect(ctx, admin.DSN)
	if err != nil {
		return err
	}
	defer conn.Close(ctx)
	for _, statement := range statements {
		if _, err := conn.Exec(ctx, statement); err != nil {
			return fmt.Errorf("%s: %w", statement, err)
		}
	}
	return nil
}

// create makes a fresh database for a scenario and returns its DSN.
func (admin *postgresAdmin) create(ctx context.Context, name string) (string, error) {
	identifier := pgx.Identifier{admin.database(name)}.Sanitize()
	if err := admin.execute(ctx, "DROP DATABASE IF EXISTS "+identifier+" WITH (FORCE)",
		"CREATE DATABASE "+identifier+" ENCODING 'UTF8' TEMPLATE template0"); err != nil {
		return "", err
	}
	return admin.dsn(name)
}

func (admin *postgresAdmin) drop(name string) {
	_ = admin.execute(context.Background(), "DROP DATABASE IF EXISTS "+pgx.Identifier{admin.database(name)}.Sanitize()+" WITH (FORCE)")
}

func (admin *postgresAdmin) tool(ctx context.Context, name string, stdin []byte, arguments ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, filepath.Join(admin.Bin, name), arguments...)
	if admin.Bin == "" {
		cmd = exec.CommandContext(ctx, name, arguments...)
	}
	var output, problems bytes.Buffer
	cmd.Stdin, cmd.Stdout, cmd.Stderr = bytes.NewReader(stdin), &output, &problems
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("%s: %w: %s", name, err, problems.String())
	}
	return output.Bytes(), nil
}

// backup is what docs/operate/upgrades tells an operator to keep: the data
// directory, and on PostgreSQL a pg_dump beside it.
type backup struct {
	options    upgradeOptions
	deployment *Deployment
	files      string
	dump       []byte
}

func takeBackup(ctx context.Context, options upgradeOptions, deployment *Deployment) (*backup, error) {
	kept := &backup{options: options, deployment: deployment, files: filepath.Join(deployment.Dir, "backup")}
	if err := os.CopyFS(kept.files, os.DirFS(deployment.DataDir())); err != nil {
		return nil, err
	}
	if deployment.Driver == "postgres" {
		dump, err := options.Admin.tool(ctx, "pg_dump", nil, deployment.DSN)
		if err != nil {
			return nil, err
		}
		kept.dump = dump
	}
	return kept, nil
}

func (kept *backup) restore(ctx context.Context) error {
	if err := os.RemoveAll(kept.deployment.DataDir()); err != nil {
		return err
	}
	if err := os.CopyFS(kept.deployment.DataDir(), os.DirFS(kept.files)); err != nil {
		return err
	}
	if kept.deployment.Driver != "postgres" {
		return nil
	}
	if _, err := kept.options.Admin.create(ctx, kept.options.name()); err != nil {
		return err
	}
	_, err := kept.options.Admin.tool(ctx, "psql", kept.dump, "--quiet", "--set", "ON_ERROR_STOP=1", kept.deployment.DSN)
	return err
}
