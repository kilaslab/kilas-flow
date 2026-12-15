package main

import (
	"debug/buildinfo"
	"fmt"
	"net"
	"net/url"
	"strings"
)

// checkAdminHost refuses an admin URL that points anywhere but this machine
// unless the caller says so: the tool creates and drops databases there and
// resets pg_stat_statements for the whole cluster.
func checkAdminHost(dsn string, allowRemote bool) error {
	if allowRemote {
		return nil
	}
	parsed, err := url.Parse(dsn)
	if err != nil || (parsed.Scheme != "postgres" && parsed.Scheme != "postgresql") {
		return fmt.Errorf("-admin-dsn must be a postgres:// URL")
	}
	host := parsed.Hostname()
	if host == "" {
		// No host means a Unix socket, which is this machine; a host= query
		// parameter can still name another one.
		host = parsed.Query().Get("host")
	}
	if isLocalHost(host) {
		return nil
	}
	return fmt.Errorf("-admin-dsn host %q is not this machine; pass -allow-remote-db if it really is a throwaway server", host)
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
