// Package endpointaddr says where a workspace's API endpoints are reached.
//
// Every workspace is served at /endpoints/<handle> on the instance. The
// instance may also name a host of its own for the API (endpoints.public_url),
// which serves the default workspace at its root: https://api.example.com/v1/…
// with no handle. The router, the management API, the editor and the OpenAPI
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
