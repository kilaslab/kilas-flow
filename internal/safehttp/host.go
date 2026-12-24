package safehttp

import (
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"golang.org/x/net/idna"
)

// sentAsMatched returns the request to send in place of request: the same one
// with its host in the form the policy compares.
//
// One host has many spellings: capitals, a final dot, full-width letters, an
// address written another way, a port with a leading zero. The policy and
// net/http read them all as one name, but net/http writes the Host header from
// the spelling the author chose. A service that decides by that header, as one
// that keeps some of its routes to itself does, would then see a name it does
// not know, from a request that was let through because of the name it does.
//
// The Host is always the URL's. A caller that set another one would send the
// service a name nothing here has checked.
func sentAsMatched(request *http.Request) *http.Request {
	dialled, header := hostForms(request.URL)
	if dialled == request.URL.Host && header == request.Host {
		return request
	}
	// A shallow copy, since a RoundTripper may not change the request it was
	// given.
	sent := new(http.Request)
	*sent = *request
	target := *request.URL
	target.Host = dialled
	sent.URL = &target
	sent.Host = header
	return sent
}

// hostForms returns the host of target to connect to, and the one to name in
// the request. They differ in the final dot of an absolute DNS name alone: it
// tells the resolver to leave out its search domains, and is no part of the
// name.
//
// A host with no such form, such as a name that is not a valid one or an IPv6
// address with a zone, is returned as it is.
func hostForms(target *url.URL) (dialled, header string) {
	host := target.Hostname()
	if !isASCII(host) {
		// The profile net/http itself applies before it connects.
		mapped, err := idna.Lookup.ToASCII(host)
		if err != nil {
			return target.Host, target.Host
		}
		host = mapped
	}
	host = strings.ToLower(host)
	name := strings.TrimSuffix(host, ".")
	if ip := net.ParseIP(name); ip != nil {
		host = ip.String()
		name = host
	}
	if name == "" || strings.Contains(host, "%") {
		return target.Host, target.Host
	}
	port := target.Port()
	if number, err := strconv.Atoi(port); err == nil {
		port = strconv.Itoa(number)
	}
	return joinHost(host, port), joinHost(name, port)
}

func joinHost(host, port string) string {
	switch {
	case port != "":
		return net.JoinHostPort(host, port)
	case strings.Contains(host, ":"):
		return "[" + host + "]"
	}
	return host
}

func isASCII(text string) bool {
	for index := range len(text) {
		if text[index] >= 0x80 {
			return false
		}
	}
	return true
}
