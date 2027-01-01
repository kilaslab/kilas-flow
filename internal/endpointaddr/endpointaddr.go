// Package endpointaddr says where a workspace's API endpoints are reached.
//
// Every workspace is served at /endpoints/<handle> on the instance. The
// instance may also name a host of its own for the API (endpoints.public_url),
// which serves the default workspace at its root: https://api.example.com/v1/…
// with no handle. The staging side of a workspace has a handle of its own and
// stays under /endpoints on both hosts, so no path of a production endpoint
// leads to it, and a staging address never falls through to production.
// The router, the management API, the editor and the OpenAPI
// documents all ask this one value, so none of them can name an address the
// router does not answer.
package endpointaddr

import (
	"net"
	"net/http"
	"net/url"
	"strings"
)

// Prefix is where every workspace's API is served on the instance itself.
const Prefix = "/endpoints"

// Address is the instance's API host, if it has one, and the workspace it serves.
type Address struct {
	base     string
	host     string
	tenantID string
}

// New reads endpoints.public_url. An empty or unreadable value names no host,
// so every workspace stays at its handle; config validation refuses a bad one
// before the server starts.
func New(publicURL, tenantID string) Address {
	parsed, err := url.Parse(strings.TrimSpace(publicURL))
	if err != nil || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		return Address{}
	}
	host := strings.ToLower(parsed.Host)
	return Address{base: parsed.Scheme + "://" + host, host: hostname(host), tenantID: tenantID}
}

// Base is where the workspace's endpoints start: the API host for the
// workspace it serves, with no trailing slash, and /endpoints/<handle> on this
// instance for every other.
func (address Address) Base(tenantID, handle string) string {
	if address.host != "" && tenantID == address.tenantID {
		return address.base
	}
	return Prefix + "/" + strings.ToLower(handle)
}

// StagingBase is where the workspace's staging endpoints start. It is the same
// path on the API host and on the instance, and names the host when that
// serves the workspace.
func (address Address) StagingBase(tenantID, stagingHandle string) string {
	path := Prefix + "/" + strings.ToLower(stagingHandle)
	if address.host != "" && tenantID == address.tenantID {
		return address.base + path
	}
	return path
}

// TenantID is the workspace the API host serves, empty when there is no host.
func (address Address) TenantID() string {
	if address.host == "" {
		return ""
	}
	return address.tenantID
}

// Serves reports whether a request was sent to the API host. The port is not
// compared: a proxy in front answers on its own.
func (address Address) Serves(r *http.Request) bool {
	return address.host != "" && hostname(strings.ToLower(r.Host)) == address.host
}

// hostname drops the port and a trailing dot from a Host value.
func hostname(host string) string {
	if name, _, err := net.SplitHostPort(host); err == nil {
		host = name
	}
	return strings.TrimSuffix(host, ".")
}

const (
	// StagingHandlePrefix begins every staging handle, so whoever reads an
	// address knows which side it is. No production handle has a hyphen.
	StagingHandlePrefix = "staging-"
	// StagingHandleLength is how many characters follow the prefix.
	StagingHandleLength = 16
)

// IsStagingHandle reports whether a path segment is written like a staging
// handle, whether or not a workspace has it.
func IsStagingHandle(segment string) bool {
	drawn, found := strings.CutPrefix(strings.ToLower(segment), StagingHandlePrefix)
	if !found || len(drawn) != StagingHandleLength {
		return false
	}
	for _, char := range drawn {
		if (char < 'a' || char > 'z') && (char < '2' || char > '7') {
			return false
		}
	}
	return true
}
