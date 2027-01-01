package sqlnode

import (
	"context"
	"encoding/binary"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/safehttp"
)

// askPassword is a PostgreSQL server that asks for the password in clear text and
// notes what it is told: the startup message, and the password.
func askPassword(t *testing.T) (port string, told func() (startup, password string)) {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	type answer struct{ startup, password string }
	answers := make(chan answer, 8)
	go func() {
		for {
			connection, err := listener.Accept()
			if err != nil {
				return
			}
			go func() {
				defer connection.Close()
				_ = connection.SetDeadline(time.Now().Add(5 * time.Second))
				size := make([]byte, 4)
				if _, err := io.ReadFull(connection, size); err != nil {
					return
				}
				startup := make([]byte, binary.BigEndian.Uint32(size)-4)
				if _, err := io.ReadFull(connection, startup); err != nil {
					return
				}
				_, _ = connection.Write([]byte{'R', 0, 0, 0, 8, 0, 0, 0, 3})
				head := make([]byte, 5)
				if _, err := io.ReadFull(connection, head); err != nil {
					return
				}
				password := make([]byte, binary.BigEndian.Uint32(head[1:])-4)
				_, _ = io.ReadFull(connection, password)
				answers <- answer{string(startup), strings.TrimRight(string(password), "\x00")}
			}()
		}
	}()
	_, port, _ = net.SplitHostPort(listener.Addr().String())
	return port, func() (string, string) {
		select {
		case got := <-answers:
			return got.startup, got.password
		case <-time.After(5 * time.Second):
			t.Fatal("the server was never told a password")
			return "", ""
		}
	}
}

// A credential is all a PostgreSQL connection is made of. The driver also reads
// the PG* variables and the password file of whoever runs the server, and a
// credential that leaves its password out was then signed in with the operator's,
// at whatever host the credential names.
func TestAPostgresCredentialGetsNothingFromTheHostsEnvironment(t *testing.T) {
	passwords := filepath.Join(t.TempDir(), "pgpass")
	if err := os.WriteFile(passwords, []byte("*:*:*:*:HOST-SECRET\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PGPASSFILE", passwords)
	t.Setenv("PGPASSWORD", "HOST-SECRET-TOO")
	t.Setenv("PGUSER", "host-user")
	t.Setenv("PGDATABASE", "host-database")
	t.Setenv("PGOPTIONS", "-c search_path=host_schema")
	t.Setenv("PGAPPNAME", "host-app")

	port, told := askPassword(t)
	guard := Guard{Policy: safehttp.Policy{AllowedPrivateEndpoints: []string{"127.0.0.1:" + port}}}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	connection, err := Open(ctx, DriverPostgres, map[string]string{"host": "127.0.0.1", "port": port, "user": "alya", "sslMode": "disable"}, guard)
	if err == nil {
		connection.Close()
		t.Fatal("the stub signed somebody in")
	}
	startup, password := told()
	if strings.Contains(password, "HOST-SECRET") {
		t.Errorf("the server was sent the host's password %q", password)
	}
	if strings.Contains(startup, "host") {
		t.Errorf("the server was told %q, which holds the host's own settings", startup)
	}
}
