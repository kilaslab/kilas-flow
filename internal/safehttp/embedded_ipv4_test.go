package safehttp_test

import (
	"errors"
	"net"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/safehttp"
)

// Each of these reaches, or can be made to reach, an internal IPv4 address
// through a range Go's net package does not classify as private.
func TestCheckAddressBlocksRangesThatHideAnIPv4Address(t *testing.T) {
	t.Parallel()
	policy := safehttp.DefaultPolicy()
	for address, why := range map[string]string{
		"0.0.0.1":                              "this network, dialled to the local host on Linux",
		"0.255.255.255":                        "this network, top of the range",
		"198.18.0.1":                           "benchmarking, bottom of the /15",
		"198.19.255.255":                       "benchmarking, top of the /15",
		"2002:7f00:1::1":                       "6to4 wrapping 127.0.0.1",
		"2002:a9fe:a9fe::":                     "6to4 wrapping the metadata address",
		"2002:808:808::1":                      "6to4 wrapping a public address: the range is refused whole",
		"2001:0:4136:e378:8000:63bf:80ff:fffe": "Teredo",
		"::7f00:1":                             "IPv4-compatible 127.0.0.1",
		"::a9fe:a9fe":                          "IPv4-compatible metadata address",
		"::ffff:0:7f00:1":                      "SIIT-translated 127.0.0.1",
		"64:ff9b:1::a9fe:a9fe":                 "local-use NAT64, inside the NAT64 /32 already refused",
	} {
		ip := net.ParseIP(address)
		if ip == nil {
			t.Fatalf("%s does not parse", address)
		}
		if err := policy.CheckAddress(ip); !errors.Is(err, safehttp.ErrBlocked) {
			t.Errorf("CheckAddress(%s) [%s] = %v, want ErrBlocked", address, why, err)
		}
	}
}

// The new ranges stop at their edges: their neighbours are ordinary public
// addresses, and a guard that refused them would break real integrations.
func TestTheNewRangesDoNotReachTheirPublicNeighbours(t *testing.T) {
	t.Parallel()
	policy := safehttp.DefaultPolicy()
	for _, address := range []string{
		"1.0.0.1",
		"198.17.255.255",
		"198.20.0.1",
		"2001:4860:4860::8888", // under 2001::/16 but outside Teredo's /32
		"2003::1",              // the /16 after 6to4
		"2001:1::1",
	} {
		if err := policy.CheckAddress(net.ParseIP(address)); err != nil {
			t.Errorf("CheckAddress(%s) = %v, want allowed", address, err)
		}
	}
}

// The reason names the range, so an operator reading a refused request in a
// log can tell a 6to4 address from a typo.
func TestARefusalNamesTheRangeThatCaughtIt(t *testing.T) {
	t.Parallel()
	policy := safehttp.DefaultPolicy()
	for address, reason := range map[string]string{
		"2002:7f00:1::1":  "6to4",
		"2001:0:1::1":     "Teredo",
		"::7f00:1":        "IPv4-compatible",
		"::ffff:0:7f00:1": "IPv4-translated",
		"0.0.0.1":         "this-network",
		"198.18.0.1":      "benchmarking",
	} {
		err := policy.CheckAddress(net.ParseIP(address))
		if err == nil || !strings.Contains(err.Error(), reason) {
			t.Errorf("CheckAddress(%s) = %v, want it to name %q", address, err, reason)
		}
	}
}

// AllowPrivateNetworks still opens them, as it opens every other internal
// range: a self-hosted install that runs 6to4 on purpose keeps its switch.
func TestAllowPrivateNetworksStillOpensTheNewRanges(t *testing.T) {
	t.Parallel()
	policy := safehttp.DefaultPolicy()
	policy.AllowPrivateNetworks = true
	for _, address := range []string{"2002:7f00:1::1", "0.0.0.1", "::ffff:0:7f00:1"} {
		if err := policy.CheckAddress(net.ParseIP(address)); err != nil {
			t.Errorf("CheckAddress(%s) with private networks allowed = %v", address, err)
		}
	}
}

// End to end: a URL whose host is such a literal never connects.
func TestTheClientRefusesToDialAnEmbeddedLoopbackLiteral(t *testing.T) {
	t.Parallel()
	server, hits := countingServer(t)
	port := strings.Split(endpointOf(t, server.URL), ":")[1]
	client := safehttp.NewClient(safehttp.DefaultPolicy())
	for _, host := range []string{"[::ffff:0:7f00:1]", "[2002:7f00:1::1]", "[::7f00:1]", "0.0.0.1"} {
		response, err := client.Get("http://" + host + ":" + port + "/")
		if response != nil {
			response.Body.Close()
		}
		if !errors.Is(err, safehttp.ErrBlocked) {
			t.Errorf("Get(%s) error = %v, want ErrBlocked", host, err)
		}
	}
	if hits.Load() != 0 {
		t.Errorf("the loopback server was reached %d time(s)", hits.Load())
	}
}
