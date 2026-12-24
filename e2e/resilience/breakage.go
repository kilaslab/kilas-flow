package main

import (
	"context"
	"database/sql"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5"
)

// cluster is a PostgreSQL server of the tool's own, so a scenario can crash
// it. It needs initdb and pg_ctl; the server refuses to run as root, so root
// runs it as the postgres user.
type cluster struct {
	bin, dir string
	log      string // where the server's log is kept when dir goes
	port     int
	as       *syscall.Credential
}

func newCluster(ctx context.Context, bin, workDir string) (*cluster, error) {
	port, err := freePort()
	if err != nil {
		return nil, err
	}
	server := &cluster{bin: bin, port: port, log: filepath.Join(workDir, fmt.Sprintf("postgres-%d.log", port))}
	if os.Getuid() == 0 {
		account, err := user.Lookup("postgres")
		if err != nil {
			return nil, err
		}
		uid, _ := strconv.ParseUint(account.Uid, 10, 32)
		gid, _ := strconv.ParseUint(account.Gid, 10, 32)
		server.as = &syscall.Credential{Uid: uint32(uid), Gid: uint32(gid)}
	}
	if server.dir, err = os.MkdirTemp("", "kilasflow-pg-"); err != nil {
		return nil, err
	}
	if server.as != nil {
		if err := os.Chown(server.dir, int(server.as.Uid), int(server.as.Gid)); err != nil {
			return nil, err
		}
	}
	if err := server.control(ctx, "initdb", "-D", server.data(), "-A", "trust", "-U", "postgres", "-E", "UTF8", "--locale=C.UTF-8"); err != nil {
		server.close()
		return nil, err
	}
	if err := server.start(ctx); err != nil {
		server.close()
		return nil, err
	}
	return server, nil
}

func (server *cluster) data() string { return filepath.Join(server.dir, "data") }

func (server *cluster) control(ctx context.Context, name string, arguments ...string) error {
	cmd := exec.CommandContext(ctx, filepath.Join(server.bin, name), arguments...)
	cmd.Dir = server.dir
	cmd.SysProcAttr = &syscall.SysProcAttr{Credential: server.as}
	output, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("%s: %w: %s", name, err, output)
	}
	return nil
}

func (server *cluster) start(ctx context.Context) error {
	return server.control(ctx, "pg_ctl", "-D", server.data(), "-l", filepath.Join(server.dir, "log"), "-w",
		"-o", fmt.Sprintf("-p %d -c listen_addresses=127.0.0.1 -c unix_socket_directories= -c max_connections=150", server.port), "start")
}

// crash ends the server the way a power cut does to its clients: no
// checkpoint, no goodbye, and recovery from the WAL at the next start.
func (server *cluster) crash(ctx context.Context) error {
	return server.control(ctx, "pg_ctl", "-D", server.data(), "-m", "immediate", "-w", "stop")
}

// readOnly has the server refuse every write, as a standby does and as some
// providers do when the disk is full, or take them again.
func (server *cluster) readOnly(ctx context.Context, on bool) error {
	db, err := sql.Open("pgx", server.url("postgres"))
	if err != nil {
		return err
	}
	defer db.Close()
	value := "off"
	if on {
		value = "on"
	}
	for _, statement := range []string{
		"ALTER SYSTEM SET default_transaction_read_only = " + value,
		"SELECT pg_reload_conf()",
	} {
		if _, err := db.ExecContext(ctx, statement); err != nil {
			return fmt.Errorf("%s: %w", statement, err)
		}
	}
	// The server reads its settings again a moment later.
	return eventually(ctx, 10*time.Second, func() error {
		now, err := column(ctx, db, "SELECT setting FROM pg_settings WHERE name = 'default_transaction_read_only'")
		if err == nil && !slices.Equal(now, []string{value}) {
			err = fmt.Errorf("default_transaction_read_only is %v, want %s", now, value)
		}
		return err
	})
}

func (server *cluster) close() {
	_ = server.crash(context.Background())
	if content, err := os.ReadFile(filepath.Join(server.dir, "log")); err == nil {
		_ = os.WriteFile(server.log, content, 0o600)
	}
	_ = os.RemoveAll(server.dir)
}

func (server *cluster) address() string { return fmt.Sprintf("127.0.0.1:%d", server.port) }

func (server *cluster) dsn(address string) string {
	return "postgres://postgres@" + address + "/kilasflow?sslmode=disable"
}

func (server *cluster) url(database string) string {
	return "postgres://postgres@" + server.address() + "/" + database + "?sslmode=disable"
}

// openShop makes the database of a customer's own system, with one product.
func (server *cluster) openShop(ctx context.Context) error {
	conn, err := pgx.Connect(ctx, server.url("postgres"))
	if err != nil {
		return err
	}
	defer conn.Close(ctx)
	if _, err := conn.Exec(ctx, "CREATE DATABASE shop"); err != nil {
		return err
	}
	return fillShop(ctx, server.url("shop"))
}

func fillShop(ctx context.Context, dsn string) error {
	shop, err := pgx.Connect(ctx, dsn)
	if err != nil {
		return err
	}
	defer shop.Close(ctx)
	_, err = shop.Exec(ctx, fmt.Sprintf(`CREATE TABLE stock (pieces int NOT NULL); INSERT INTO stock VALUES (%d);
		CREATE TABLE orders (key text PRIMARY KEY); CREATE TABLE lines (key text NOT NULL)`, stock))
	return err
}

func (server *cluster) createDatabase(ctx context.Context) error {
	conn, err := pgx.Connect(ctx, server.url("postgres"))
	if err != nil {
		return err
	}
	defer conn.Close(ctx)
	_, err = conn.Exec(ctx, "CREATE DATABASE kilasflow")
	return err
}

// proxy stands between a process and its database, and can slow the line down
// or freeze it. Frozen, connections stay open and nothing arrives: what a
// broken network looks like, where a dead server would refuse.
type proxy struct {
	listener net.Listener
	target   string

	mu     sync.Mutex
	delay  time.Duration
	frozen chan struct{} // nil when the line is open, closed when it thaws
	open   map[net.Conn]bool
}

func newProxy(target string) (*proxy, error) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	line := &proxy{listener: listener, target: target, open: map[net.Conn]bool{}}
	go line.serve()
	return line, nil
}

func (line *proxy) address() string { return line.listener.Addr().String() }

func (line *proxy) serve() {
	for {
		client, err := line.listener.Accept()
		if err != nil {
			return
		}
		server, err := net.Dial("tcp", line.target)
		if err != nil {
			client.Close()
			continue
		}
		line.mu.Lock()
		line.open[client], line.open[server] = true, true
		line.mu.Unlock()
		go line.pump(client, server)
		go line.pump(server, client)
	}
}

func (line *proxy) pump(from, to net.Conn) {
	defer from.Close()
	defer to.Close()
	buffer := make([]byte, 64<<10)
	for {
		count, err := from.Read(buffer)
		if count > 0 {
			line.mu.Lock()
			delay, frozen := line.delay, line.frozen
			line.mu.Unlock()
			if frozen != nil {
				<-frozen
			}
			time.Sleep(delay)
			if _, err := to.Write(buffer[:count]); err != nil {
				return
			}
		}
		if err != nil {
			return
		}
	}
}

func (line *proxy) slow(delay time.Duration) {
	line.mu.Lock()
	defer line.mu.Unlock()
	line.delay = delay
}

func (line *proxy) freeze() {
	line.mu.Lock()
	defer line.mu.Unlock()
	if line.frozen == nil {
		line.frozen = make(chan struct{})
	}
}

func (line *proxy) thaw() {
	line.mu.Lock()
	defer line.mu.Unlock()
	if line.frozen != nil {
		close(line.frozen)
		line.frozen = nil
	}
}

func (line *proxy) close() {
	line.listener.Close()
	line.thaw()
	line.mu.Lock()
	defer line.mu.Unlock()
	for conn := range line.open {
		conn.Close()
	}
}

// clock moves the wall clock of the processes that carry it, and of nothing
// else. buildWithClock builds such a binary: the standard library's time.Now
// adds an offset it reads from a memory-mapped file. The monotonic clock is
// left alone, which is what a real step of the wall clock does.
type clock struct {
	path string
	file *os.File
}

const clockVariable = "RESILIENCE_CLOCK"

func newClock(dir string) (*clock, error) {
	path := filepath.Join(dir, "clock")
	file, err := os.Create(path)
	if err != nil {
		return nil, err
	}
	return &clock{path: path, file: file}, (&clock{file: file}).set(0)
}

func (offset *clock) set(jump time.Duration) error {
	encoded := make([]byte, 8)
	binary.NativeEndian.PutUint64(encoded, uint64(jump))
	_, err := offset.file.WriteAt(encoded, 0)
	return err
}

const clockSource = `package time

import (
	"sync/atomic"
	"syscall"
	"unsafe"
)

var stepped = func() *int64 {
	var none int64
	path, found := syscall.Getenv("` + clockVariable + `")
	if !found {
		return &none
	}
	file, err := syscall.Open(path, syscall.O_RDONLY, 0)
	if err != nil {
		panic("open the test clock: " + err.Error())
	}
	page, err := syscall.Mmap(file, 0, 8, syscall.PROT_READ, syscall.MAP_SHARED)
	if err != nil {
		panic("map the test clock: " + err.Error())
	}
	return (*int64)(unsafe.Pointer(&page[0]))
}()

func step(sec int64, nsec int32) (int64, int32) {
	if stepped == nil {
		return sec, nsec
	}
	total := int64(nsec) + atomic.LoadInt64(stepped)%1e9
	sec += atomic.LoadInt64(stepped) / 1e9
	switch {
	case total >= 1e9:
		sec, total = sec+1, total-1e9
	case total < 0:
		sec, total = sec-1, total+1e9
	}
	return sec, int32(total)
}
`

// buildWithClock builds ./cmd/kilasflow with a time.Now that a clock moves.
func buildWithClock(ctx context.Context, dir string) (string, error) {
	root, err := exec.CommandContext(ctx, "go", "env", "GOROOT").Output()
	if err != nil {
		return "", err
	}
	library := filepath.Join(strings.TrimSpace(string(root)), "src", "time")
	source, err := os.ReadFile(filepath.Join(library, "time.go"))
	if err != nil {
		return "", err
	}
	const reading = "\tsec, nsec, mono := runtimeNow()\n"
	if strings.Count(string(source), reading) != 1 {
		return "", errors.New("this Go release reads the clock another way: the clock scenario needs a look")
	}
	patched := strings.Replace(string(source), reading, reading+"\tsec, nsec = step(sec, nsec)\n", 1)
	return buildOverlaid(ctx, dir, "clock", map[string]string{
		filepath.Join(library, "time.go"):            patched,
		filepath.Join(library, "resilience_step.go"): clockSource,
	})
}

// buildWithBug builds ./cmd/kilasflow with a No Operation node that panics, as
// a node with a bug does.
func buildWithBug(ctx context.Context, dir string) (string, error) {
	path, err := filepath.Abs(filepath.Join("nodes", "flow.go"))
	if err != nil {
		return "", err
	}
	source, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	body := regexp.MustCompile(`(?m)^func executeNoOp\(.*\{$`)
	if len(body.FindAll(source, -1)) != 1 {
		return "", errors.New("the No Operation node is somewhere else now: the panic scenarios need a look")
	}
	return buildOverlaid(ctx, dir, "bug", map[string]string{path: body.ReplaceAllString(string(source), "$0\n\tpanic(\"this node has a bug\")")})
}

// buildOverlaid builds ./cmd/kilasflow with other contents for some files,
// which stay as they are on disk.
func buildOverlaid(ctx context.Context, dir, name string, contents map[string]string) (string, error) {
	replace := object{}
	for path, content := range contents {
		file := filepath.Join(dir, name+"-"+filepath.Base(path))
		if err := os.WriteFile(file, []byte(content), 0o600); err != nil {
			return "", err
		}
		replace[path] = file
	}
	overlay, err := json.Marshal(object{"Replace": replace})
	if err != nil {
		return "", err
	}
	overlayFile, output := filepath.Join(dir, "overlay.json"), filepath.Join(dir, "kilasflow-"+name)
	if err := os.WriteFile(overlayFile, overlay, 0o600); err != nil {
		return "", err
	}
	cmd := exec.CommandContext(ctx, "go", "build", "-overlay", overlayFile, "-o", output, "./cmd/kilasflow")
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0")
	if message, err := cmd.CombinedOutput(); err != nil {
		return "", fmt.Errorf("build with another %s: %w: %s", name, err, message)
	}
	return output, nil
}

// smallDisk mounts a tmpfs of a few megabytes, which needs root, and returns
// a way to fill it up and to free it again.
type smallDisk struct {
	dir    string
	filler string
}

func newSmallDisk(ctx context.Context, dir string, mebibytes int) (*smallDisk, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	output, err := exec.CommandContext(ctx, "mount", "-t", "tmpfs", "-o", fmt.Sprintf("size=%dm", mebibytes), "tmpfs", dir).CombinedOutput()
	if err != nil {
		return nil, fmt.Errorf("mount: %w: %s", err, output)
	}
	return &smallDisk{dir: dir, filler: filepath.Join(dir, "filler")}, nil
}

func (disk *smallDisk) fill() error {
	file, err := os.Create(disk.filler)
	if err != nil {
		return err
	}
	defer file.Close()
	_, err = io.Copy(file, zeros{})
	if !errors.Is(err, syscall.ENOSPC) {
		return fmt.Errorf("filling the disk ended with %w", err)
	}
	return nil
}

func (disk *smallDisk) free() error { return os.Remove(disk.filler) }

func (disk *smallDisk) close() { _ = exec.Command("umount", "-l", disk.dir).Run() }

type zeros struct{}

func (zeros) Read(buffer []byte) (int, error) { clear(buffer); return len(buffer), nil }
