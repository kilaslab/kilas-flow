package signin

import (
	"encoding/hex"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"slices"
	"strings"

	"github.com/kilaslab/kilas-flow/internal/config"
)

// forwardingHeaders are what proxies and tunnels add to a request they pass on.
// One of them is enough to say that the visitor may be anywhere. A name that
// ends in a dash stands for every header that starts with it.
var forwardingHeaders = []string{
	"Forwarded", "Via", "X-Forwarded-", "X-Original-", "X-Envoy-", "X-Real-Ip",
	"X-Client-Ip", "X-Cluster-Client-Ip", "True-Client-Ip", "Cf-", "Fly-", "X-Azure-", "X-Amzn-", "X-Appengine-",
}

// browserConnection is the Connection header of every browser's HTTP/1.1 request,
// letter for letter: Apache writes its own as Keep-Alive.
const browserConnection = "keep-alive"

// FromThisComputer says whether a request can only have come from the computer
// this server runs on. It is what spares the person who starts a new server on
// their own machine the code from the log.
//
// Nothing in a request proves where it came from, so this asks for everything
// at once and says no when anything is missing:
//
//   - the port is reachable from this computer alone. Either the connection
//     itself is a loopback one, or this server runs in a container and
//     server.published_on says that its port is published on a loopback address;
//   - the address in the browser is a loopback name, which a page that points
//     its own name at 127.0.0.1 cannot have;
//   - no proxy says that it passed the request on, and none is configured;
//   - the connection header is a browser's own. It speaks about one connection,
//     so what passes a request on over a second one replaces it or leaves it
//     out: nginx, Caddy, HAProxy and Apache do unless they are told otherwise,
//     also where their settings add no forwarding header and put localhost in
//     place of the public name;
//   - a browser that names the page it was on names this one, so another site
//     open in the same browser cannot send it.
//
// What is left is something on this computer that passes whole connections on, such
// as a TCP tunnel, and a proxy that adds no header and writes the same connection
// header a browser does. A small one in Node or Python can: their HTTP clients say
// keep-alive too. Behind one, a stranger only has to call the server localhost. Two
// things keep that small. The caller asks this only in the first hour of a server that nobody has
// used (see the setup operations), and the guides say to set server.public_url,
// which ends the exemption, before anything is published.
func FromThisComputer(r *http.Request, cfg config.Server) bool {
	if cfg.PublicURL != "" && !isLoopbackURL(cfg.PublicURL) {
		return false
	}
	if !r.ProtoAtLeast(1, 1) || !isLoopbackHost(r.Host) {
		return false
	}
	if wasForwarded(r.Header) || !slices.Equal(r.Header["Connection"], []string{browserConnection}) {
		return false
	}
	if origin := r.Header.Get("Origin"); origin != "" && !strings.EqualFold(origin, "http://"+r.Host) {
		return false
	}
	if site := r.Header.Get("Sec-Fetch-Site"); site != "" && site != "same-origin" {
		return false
	}

	remote, remoteOK := addressOf(r.RemoteAddr)
	localAddr, isAddr := r.Context().Value(http.LocalAddrContextKey).(net.Addr)
	if !remoteOK || !isAddr {
		return false
	}
	local, localOK := addressOf(localAddr.String())
	if !localOK {
		return false
	}
	if remote.IsLoopback() {
		return local.IsLoopback()
	}
	// Behind a published port a visitor from this computer arrives as the
	// gateway of the container's network. Any other address is another container,
	// or a computer that was routed past the published address, which Docker
	// before 28 lets the others on a local network do.
	gateway, known := defaultGateway()
	return publishedOnLoopback(cfg.PublishedOn) && known && remote == gateway
}

func wasForwarded(header http.Header) bool {
	for name := range header {
		for _, forwarding := range forwardingHeaders {
			if name == forwarding || strings.HasSuffix(forwarding, "-") && strings.HasPrefix(name, forwarding) {
				return true
			}
		}
	}
	return false
}

// routes is where Linux lists its IPv4 routes; a test puts its own list in.
var routes = "/proc/net/route"

// defaultGateway is the address this computer sends everything through that is
// not on its own networks. A system without the list has none that is known.
func defaultGateway() (netip.Addr, bool) {
	contents, err := os.ReadFile(routes)
	if err != nil {
		return netip.Addr{}, false
	}
	for line := range strings.Lines(string(contents)) {
		// Iface, Destination, Gateway, Flags, RefCnt, Use, Metric, Mask, ...:
		// addresses in hexadecimal, the first byte last.
		fields := strings.Fields(line)
		if len(fields) < 8 || fields[1] != "00000000" || fields[7] != "00000000" {
			continue
		}
		raw, err := hex.DecodeString(fields[2])
		if err != nil || len(raw) != 4 {
			continue
		}
		return netip.AddrFrom4([4]byte{raw[3], raw[2], raw[1], raw[0]}), true
	}
	return netip.Addr{}, false
}

func publishedOnLoopback(published string) bool {
	host, _, err := net.SplitHostPort(published)
	return err == nil && isLoopbackName(host)
}

func isLoopbackURL(raw string) bool {
	parsed, err := url.Parse(raw)
	return err == nil && isLoopbackName(parsed.Hostname())
}

// isLoopbackHost reads a Host header, with or without a port.
func isLoopbackHost(host string) bool {
	if name, _, err := net.SplitHostPort(host); err == nil {
		return isLoopbackName(name)
	}
	return isLoopbackName(strings.TrimSuffix(strings.TrimPrefix(host, "["), "]"))
}

func isLoopbackName(name string) bool {
	if strings.EqualFold(name, "localhost") {
		return true
	}
	address, err := netip.ParseAddr(name)
	return err == nil && address.Unmap().IsLoopback()
}

func addressOf(hostPort string) (netip.Addr, bool) {
	parsed, err := netip.ParseAddrPort(hostPort)
	if err != nil {
		return netip.Addr{}, false
	}
	return parsed.Addr().Unmap(), true
}
