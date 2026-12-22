// Package redistest is an in-process Redis server for tests: the handful of
// commands the Redis node sends, kept in memory, on a loopback port. It exists
// so the client, the node and the credential test are each proven against the
// wire protocol without a Redis binary or a third-party fake.
package redistest

import (
	"bufio"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"fmt"
	"io"
	"math/big"
	"net"
	"path"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// Server is one fake Redis. The zero value is not usable; call Start.
type Server struct {
	listener net.Listener

	mu       sync.Mutex
	user     string
	password string
	values   map[string]any // string, []string, map[string]string or map[string]bool
	ttls     map[string]string
	commands [][]string
	silent   map[string]bool
	raw      map[string]string
}

// Start listens on a loopback port and serves until the test ends.
func Start(t testing.TB) *Server {
	t.Helper()
	return start(t, nil)
}

// StartTLS is Start behind TLS, with a certificate nothing trusts: a client
// reaches it only by skipping verification.
func StartTLS(t testing.TB) *Server {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	template := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "redistest"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		IPAddresses: []net.IP{net.ParseIP("127.0.0.1")},
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatalf("create certificate: %v", err)
	}
	return start(t, &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}}})
}

func start(t testing.TB, secured *tls.Config) *Server {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	if secured != nil {
		listener = tls.NewListener(listener, secured)
	}
	server := &Server{
		listener: listener, values: map[string]any{}, ttls: map[string]string{},
		silent: map[string]bool{}, raw: map[string]string{},
	}
	go server.serve()
	t.Cleanup(func() { _ = listener.Close() })
	return server
}

// Host and Port are where the server listens.
func (server *Server) Host() string {
	host, _, _ := net.SplitHostPort(server.listener.Addr().String())
	return host
}

func (server *Server) Port() string {
	_, port, _ := net.SplitHostPort(server.listener.Addr().String())
	return port
}

// Endpoint is host:port, the form an allowed_private_endpoints entry takes.
func (server *Server) Endpoint() string { return server.listener.Addr().String() }

// RequireLogin makes the server refuse every command until AUTH succeeds. An
// empty user accepts the password-only form.
func (server *Server) RequireLogin(user, password string) {
	server.mu.Lock()
	defer server.mu.Unlock()
	server.user, server.password = user, password
}

// NeverAnswer makes the server read the named command and say nothing.
func (server *Server) NeverAnswer(command string) {
	server.mu.Lock()
	defer server.mu.Unlock()
	server.silent[strings.ToUpper(command)] = true
}

// AnswerRaw makes the server answer the named command with these exact bytes.
func (server *Server) AnswerRaw(command, reply string) {
	server.mu.Lock()
	defer server.mu.Unlock()
	server.raw[strings.ToUpper(command)] = reply
}

// Put stores a value directly: a string, a []string for a list, a
// map[string]string for a hash, or a map[string]bool for a set.
func (server *Server) Put(key string, value any) {
	server.mu.Lock()
	defer server.mu.Unlock()
	server.values[key] = value
}

// Value reads what a key holds, and TTL the seconds it was last given.
func (server *Server) Value(key string) any {
	server.mu.Lock()
	defer server.mu.Unlock()
	return server.values[key]
}

func (server *Server) TTL(key string) string {
	server.mu.Lock()
	defer server.mu.Unlock()
	return server.ttls[key]
}

// Commands is every command received so far, in order.
func (server *Server) Commands() [][]string {
	server.mu.Lock()
	defer server.mu.Unlock()
	return append([][]string(nil), server.commands...)
}

// Sent reports whether a command with this name was received.
func (server *Server) Sent(name string) bool {
	for _, command := range server.Commands() {
		if strings.EqualFold(command[0], name) {
			return true
		}
	}
	return false
}

func (server *Server) serve() {
	for {
		connection, err := server.listener.Accept()
		if err != nil {
			return
		}
		go server.handle(connection)
	}
}

func (server *Server) handle(connection net.Conn) {
	defer connection.Close()
	reader := bufio.NewReader(connection)
	authenticated := false
	for {
		command, err := readCommand(reader)
		if err != nil || len(command) == 0 {
			return
		}
		name := strings.ToUpper(command[0])
		server.mu.Lock()
		server.commands = append(server.commands, command)
		silent := server.silent[name]
		raw, hasRaw := server.raw[name]
		var reply string
		switch {
		case silent:
		case hasRaw:
			reply = raw
		case name == "AUTH":
			reply, authenticated = server.auth(command[1:])
		case server.password != "" && !authenticated:
			reply = "-NOAUTH Authentication required.\r\n"
		default:
			reply = server.run(name, command[1:])
		}
		server.mu.Unlock()
		if silent {
			// Hold the connection open and say nothing until the peer leaves.
			_, _ = io.Copy(io.Discard, reader)
			return
		}
		if _, err := io.WriteString(connection, reply); err != nil {
			return
		}
	}
}

func (server *Server) auth(arguments []string) (string, bool) {
	user, password := "", ""
	switch len(arguments) {
	case 1:
		password = arguments[0]
	case 2:
		user, password = arguments[0], arguments[1]
	}
	if server.password != "" && password == server.password && user == server.user {
		return "+OK\r\n", true
	}
	return "-WRONGPASS invalid username-password pair or user is disabled.\r\n", false
}

const wrongType = "-WRONGTYPE Operation against a key holding the wrong kind of value\r\n"

func (server *Server) run(name string, arguments []string) string {
	key := ""
	if len(arguments) > 0 {
		key = arguments[0]
	}
	switch name {
	case "PING":
		return "+PONG\r\n"
	case "SELECT":
		return "+OK\r\n"
	case "INFO":
		return bulk("# Server\r\nredis_version:7.2.4\r\ntcp_port:6379\r\n\r\n# Keyspace\r\ndb0:keys=3,expires=1,avg_ttl=0\r\n")
	case "TYPE":
		switch server.values[key].(type) {
		case string:
			return "+string\r\n"
		case []string:
			return "+list\r\n"
		case map[string]string:
			return "+hash\r\n"
		case map[string]bool:
			return "+set\r\n"
		case nil:
			return "+none\r\n"
		}
		return "+zset\r\n"
	case "GET":
		switch value := server.values[key].(type) {
		case nil:
			return "$-1\r\n"
		case string:
			return bulk(value)
		}
		return wrongType
	case "SET":
		_, exists := server.values[key]
		if condition := strings.ToUpper(arguments[len(arguments)-1]); len(arguments) > 2 && (condition == "NX" && exists || condition == "XX" && !exists) {
			return "$-1\r\n"
		}
		server.values[key] = arguments[1]
		delete(server.ttls, key)
		if len(arguments) >= 4 && strings.EqualFold(arguments[2], "EX") {
			server.ttls[key] = arguments[3]
		}
		return "+OK\r\n"
	case "DEL":
		_, existed := server.values[key]
		delete(server.values, key)
		return integer(existed)
	case "INCR":
		current, _ := server.values[key].(string)
		if current == "" {
			current = "0"
		}
		number, err := strconv.Atoi(current)
		if err != nil {
			return "-ERR value is not an integer or out of range\r\n"
		}
		server.values[key] = strconv.Itoa(number + 1)
		return ":" + strconv.Itoa(number+1) + "\r\n"
	case "EXPIRE":
		_, exists := server.values[key]
		if exists {
			server.ttls[key] = arguments[1]
		}
		return integer(exists)
	case "HSET":
		hash, isHash := server.values[key].(map[string]string)
		if server.values[key] != nil && !isHash {
			return wrongType
		}
		if hash == nil {
			hash = map[string]string{}
		}
		for index := 1; index+1 < len(arguments); index += 2 {
			hash[arguments[index]] = arguments[index+1]
		}
		server.values[key] = hash
		return ":" + strconv.Itoa((len(arguments)-1)/2) + "\r\n"
	case "HGETALL":
		hash, _ := server.values[key].(map[string]string)
		fields := make([]string, 0, len(hash))
		for field := range hash {
			fields = append(fields, field)
		}
		sort.Strings(fields)
		flat := make([]string, 0, len(hash)*2)
		for _, field := range fields {
			flat = append(flat, field, hash[field])
		}
		return array(flat)
	case "LPUSH", "RPUSH":
		list, isList := server.values[key].([]string)
		if server.values[key] != nil && !isList {
			return wrongType
		}
		for _, element := range arguments[1:] {
			if name == "LPUSH" {
				list = append([]string{element}, list...)
			} else {
				list = append(list, element)
			}
		}
		server.values[key] = list
		return ":" + strconv.Itoa(len(list)) + "\r\n"
	case "LPOP", "RPOP":
		list, _ := server.values[key].([]string)
		if len(list) == 0 {
			return "$-1\r\n"
		}
		element := list[0]
		if name == "LPOP" {
			list = list[1:]
		} else {
			element, list = list[len(list)-1], list[:len(list)-1]
		}
		server.values[key] = list
		return bulk(element)
	case "LLEN":
		list, _ := server.values[key].([]string)
		return ":" + strconv.Itoa(len(list)) + "\r\n"
	case "LRANGE":
		list, _ := server.values[key].([]string)
		start, stop, ok := listRange(arguments[1:], len(list))
		if !ok {
			return "-ERR value is not an integer or out of range\r\n"
		}
		return array(list[start:stop])
	case "LTRIM":
		list, _ := server.values[key].([]string)
		start, stop, ok := listRange(arguments[1:], len(list))
		if !ok {
			return "-ERR value is not an integer or out of range\r\n"
		}
		server.values[key] = append([]string{}, list[start:stop]...)
		return "+OK\r\n"
	case "LSET":
		list, isList := server.values[key].([]string)
		if !isList {
			return "-ERR no such key\r\n"
		}
		index, err := strconv.Atoi(arguments[1])
		if err != nil || index < 0 || index >= len(list) {
			return "-ERR index out of range\r\n"
		}
		list[index] = arguments[2]
		return "+OK\r\n"
	case "SADD":
		set, isSet := server.values[key].(map[string]bool)
		if server.values[key] != nil && !isSet {
			return wrongType
		}
		if set == nil {
			set = map[string]bool{}
		}
		for _, member := range arguments[1:] {
			set[member] = true
		}
		server.values[key] = set
		return ":" + strconv.Itoa(len(arguments)-1) + "\r\n"
	case "SMEMBERS":
		set, _ := server.values[key].(map[string]bool)
		members := make([]string, 0, len(set))
		for member := range set {
			members = append(members, member)
		}
		sort.Strings(members)
		return array(members)
	case "PUBLISH":
		return ":1\r\n"
	case "SCAN":
		return server.scan(arguments)
	}
	return fmt.Sprintf("-ERR unknown command '%s'\r\n", name)
}

// scan pages through the matching keys in name order; the cursor is an offset.
func (server *Server) scan(arguments []string) string {
	offset, _ := strconv.Atoi(arguments[0])
	pattern, count := "*", 10
	for index := 1; index+1 < len(arguments); index += 2 {
		switch strings.ToUpper(arguments[index]) {
		case "MATCH":
			pattern = arguments[index+1]
		case "COUNT":
			count, _ = strconv.Atoi(arguments[index+1])
		}
	}
	matched := make([]string, 0)
	for key := range server.values {
		if ok, _ := path.Match(pattern, key); ok {
			matched = append(matched, key)
		}
	}
	sort.Strings(matched)
	end, next := offset+count, "0"
	if end < len(matched) {
		next = strconv.Itoa(end)
	} else {
		end = len(matched)
	}
	if offset > end {
		offset = end
	}
	return "*2\r\n" + bulk(next) + array(matched[offset:end])
}

// listRange reads LRANGE and LTRIM's inclusive start and stop, negative ones
// counting from the end as Redis counts them, as a half-open slice range.
func listRange(arguments []string, length int) (int, int, bool) {
	if len(arguments) < 2 {
		return 0, 0, false
	}
	start, err := strconv.Atoi(arguments[0])
	if err != nil {
		return 0, 0, false
	}
	stop, err := strconv.Atoi(arguments[1])
	if err != nil {
		return 0, 0, false
	}
	if start < 0 {
		start += length
	}
	if stop < 0 {
		stop += length
	}
	start = max(start, 0)
	stop = min(stop+1, length)
	if start >= stop {
		return 0, 0, true
	}
	return start, stop, true
}

func bulk(value string) string {
	return "$" + strconv.Itoa(len(value)) + "\r\n" + value + "\r\n"
}

func array(values []string) string {
	var out strings.Builder
	out.WriteString("*" + strconv.Itoa(len(values)) + "\r\n")
	for _, value := range values {
		out.WriteString(bulk(value))
	}
	return out.String()
}

func integer(truth bool) string {
	if truth {
		return ":1\r\n"
	}
	return ":0\r\n"
}

// readCommand reads one command as a client writes it: an array of bulk strings.
func readCommand(reader *bufio.Reader) ([]string, error) {
	header, err := reader.ReadString('\n')
	if err != nil {
		return nil, err
	}
	count, err := strconv.Atoi(strings.TrimSpace(strings.TrimPrefix(header, "*")))
	if err != nil {
		return nil, err
	}
	command := make([]string, 0, count)
	for range count {
		lengthLine, err := reader.ReadString('\n')
		if err != nil {
			return nil, err
		}
		length, err := strconv.Atoi(strings.TrimSpace(strings.TrimPrefix(lengthLine, "$")))
		if err != nil {
			return nil, err
		}
		contents := make([]byte, length+2)
		if _, err := io.ReadFull(reader, contents); err != nil {
			return nil, err
		}
		command = append(command, string(contents[:length]))
	}
	return command, nil
}
