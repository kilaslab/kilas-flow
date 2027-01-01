// Package endpointaddr says where a workspace's API endpoints are reached.
//
// Every workspace is served at /endpoints/<handle> on the instance. The
// instance may also name a host of its own for the API (endpoints.public_url),
// which serves the default workspace at its root: https://api.example.com/v1/…
// with no handle. And each workspace may name a host of its own, such as
// api.acme.com, which serves that workspace at its root the same way. The
// staging side of a workspace has a handle of its own and stays under
// /endpoints on every host, so no path of a production endpoint leads to it,
// and a staging address never falls through to production. The router, the
// management API, the editor and the OpenAPI documents all ask this one value,
// so none of them can name an address the router does not answer.
package endpointaddr

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/kilaslab/kilas-flow/internal/freshcache"
)

// Prefix is where every workspace's API is served on the instance itself.
const Prefix = "/endpoints"

// Address is the instance's API host, if it has one, the workspace it serves,
// and the hosts workspaces named for themselves.
type Address struct {
	base     string
	host     string
	tenantID string
	// instance is the host of server.public_url, which never serves the API.
	instance string
	// scheme and port are how a workspace's own host is reached: those of the
	// API host, else of the instance. A proxy in front answers every name on
	// the same ones.
	scheme string
	port   string
	hosts  *Hosts
}

// New reads endpoints.public_url. An empty or unreadable value names no host,
// so every workspace stays at its handle; config validation refuses a bad one
// before the server starts.
func New(publicURL, tenantID string) Address {
	parsed, err := url.Parse(strings.TrimSpace(publicURL))
	if err != nil || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		return Address{scheme: "https"}
	}
	host := strings.ToLower(parsed.Host)
	return Address{base: parsed.Scheme + "://" + host, host: hostname(host), tenantID: tenantID, scheme: parsed.Scheme, port: parsed.Port()}
}

// WithHosts serves each workspace that named a host of its own at that host.
// instanceURL is server.public_url: its host is never a workspace's, and when
// there is no API host a workspace's host is reached with its scheme and port.
func (address Address) WithHosts(hosts *Hosts, instanceURL string) Address {
	address.hosts = hosts
	if parsed, err := url.Parse(strings.TrimSpace(instanceURL)); err == nil && parsed.Host != "" {
		address.instance = hostname(strings.ToLower(parsed.Host))
		if address.host == "" && (parsed.Scheme == "http" || parsed.Scheme == "https") {
			address.scheme, address.port = parsed.Scheme, parsed.Port()
		}
	}
	if address.scheme == "" {
		address.scheme = "https"
	}
	return address
}

// Base is where the workspace's endpoints start, with no trailing slash: its
// own host when it named one, the API host for the workspace that serves, and
// /endpoints/<handle> on this instance for every other. A host that cannot be
// read right now gives the next of these, which answers too.
func (address Address) Base(ctx context.Context, tenantID, handle string) string {
	if host, err := address.Host(ctx, tenantID); err == nil && host != "" {
		return address.Origin(host)
	}
	if address.host != "" && tenantID == address.tenantID {
		return address.base
	}
	return Prefix + "/" + strings.ToLower(handle)
}

// StagingBase is where the workspace's staging endpoints start. It is the same
// path on the instance and on every host that serves the workspace, and names
// the host Base names.
func (address Address) StagingBase(ctx context.Context, tenantID, stagingHandle string) string {
	path := Prefix + "/" + strings.ToLower(stagingHandle)
	if base := address.Base(ctx, tenantID, ""); base != Prefix+"/" {
		return base + path
	}
	return path
}

// Origin is where a workspace host is reached: scheme://host[:port].
func (address Address) Origin(host string) string {
	scheme := address.scheme
	if scheme == "" {
		scheme = "https"
	}
	if address.port != "" {
		host = net.JoinHostPort(host, address.port)
	}
	return scheme + "://" + host
}

// Host is the host the workspace named for itself, empty when it named none.
func (address Address) Host(ctx context.Context, tenantID string) (string, error) {
	if address.hosts == nil {
		return "", nil
	}
	hosts, err := address.hosts.all(ctx)
	if err != nil {
		return "", err
	}
	for host, tenant := range hosts {
		if tenant == tenantID {
			return host, nil
		}
	}
	return "", nil
}

// Tenant is the workspace a request was sent to by its host: the one that
// named the host, or the API host's. It reports false for every other host,
// the instance's own among them. The port is not compared: a proxy in front
// answers on its own.
func (address Address) Tenant(r *http.Request) (string, bool, error) {
	name := hostname(strings.ToLower(r.Host))
	if name == "" || name == address.instance {
		return "", false, nil
	}
	if address.hosts != nil {
		hosts, err := address.hosts.all(r.Context())
		if err != nil {
			return "", false, err
		}
		if tenant, found := hosts[name]; found {
			return tenant, true, nil
		}
	}
	if address.host != "" && name == address.host {
		return address.tenantID, true, nil
	}
	return "", false, nil
}

// Reserved reports whether a host is the instance's own or its API host, which
// no workspace may name.
func (address Address) Reserved(host string) bool {
	return host == address.instance || (address.host != "" && host == address.host)
}

// ErrHostInvalid is a value that is not a host name a workspace may be served
// at.
var ErrHostInvalid = errors.New("not a host name")

// CheckHost reads a host name as a workspace names it: without a scheme, port
// or path, as in api.acme.com. It returns the name lower-cased with no trailing
// dot. An IP address, localhost itself and a name with a single label are
// refused: none is a name of the workspace's own.
func CheckHost(raw string) (string, error) {
	host := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(raw)), ".")
	if host == "" || len(host) > 253 || net.ParseIP(host) != nil || host == "localhost" {
		return "", ErrHostInvalid
	}
	labels := strings.Split(host, ".")
	if len(labels) < 2 {
		return "", ErrHostInvalid
	}
	for _, label := range labels {
		if len(label) == 0 || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return "", ErrHostInvalid
		}
		for _, c := range label {
			if (c < 'a' || c > 'z') && (c < '0' || c > '9') && c != '-' {
				return "", ErrHostInvalid
			}
		}
	}
	return host, nil
}

// Hostname is a Host value's name, lower-cased, without its port or a
// trailing dot.
func Hostname(host string) string { return hostname(strings.ToLower(host)) }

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

// HostStore reads every workspace's host, host to tenant.
type HostStore interface {
	EndpointHosts(ctx context.Context) (map[string]string, error)
}

// hostsAge is how old the hosts may be before they are read again: naming or
// clearing a host takes effect at once on the process that wrote it, when it
// follows changes, and within twice this on every other.
const hostsAge = time.Second

// Hosts is every workspace's host, read for every request that may name one
// and so kept for a moment rather than read each time.
type Hosts struct {
	store HostStore
	cache *freshcache.Cache[map[string]string]
}

// NewHosts reads the hosts from store. changes, if set, is when this process
// wrote them; nothing read before that is used.
func NewHosts(store HostStore, changes *freshcache.Changes) *Hosts {
	cache := freshcache.New[map[string]string](hostsAge, 1)
	if changes != nil {
		cache.Following(changes)
	}
	return &Hosts{store: store, cache: cache}
}

func (hosts *Hosts) all(ctx context.Context) (map[string]string, error) {
	if hosts == nil || hosts.store == nil {
		return nil, nil
	}
	return hosts.cache.Get(ctx, "", hosts.store.EndpointHosts)
}
