package main

import (
	"debug/buildinfo"
	"fmt"
	"net"
	"strings"

	"github.com/jackc/pgx/v5/pgconn"
)

// checkAdminHost refuses an admin URL that points anywhere but this machine
// unless the caller says so: the tool creates and drops databases there and
// resets pg_stat_statements for the whole cluster.
func checkAdminHost(dsn string, allowRemote bool) error {
	if allowRemote {
		return nil
	}
	// Ask pgx where it would connect, not net/url: pgx reads userinfo, a
	// host= parameter, service files and PGHOST the way libpq does, and
	// net/url would be fooled by any of them.
	config, err := pgconn.ParseConfig(dsn)
	if err != nil {
		return fmt.Errorf("-admin-dsn: %w", err)
	}
	hosts := []string{config.Host}
	for _, fallback := range config.Fallbacks {
		hosts = append(hosts, fallback.Host)
	}
	for _, host := range hosts {
		if !isLocalHost(host) {
			return fmt.Errorf("-admin-dsn connects to %q, which is not this machine; pass -allow-remote-db if it really is a throwaway server", host)
		}
	}
	return nil
}

func isLocalHost(host string) bool {
	if host == "" || strings.HasPrefix(host, "/") || strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// binaryRevision is the VCS commit recorded in a Go binary, with "-dirty"
// when it was built from a modified tree, or "" when it was not recorded.
func binaryRevision(path string) string {
	info, err := buildinfo.ReadFile(path)
	if err != nil {
		return ""
	}
	revision, modified := "", false
	for _, setting := range info.Settings {
		switch setting.Key {
		case "vcs.revision":
			revision = setting.Value
		case "vcs.modified":
			modified = setting.Value == "true"
		}
	}
	if revision != "" && modified {
		revision += "-dirty"
	}
	return revision
}
