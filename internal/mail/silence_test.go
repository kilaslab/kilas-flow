package mail_test

import (
	"bufio"
	"context"
	"crypto/tls"
	"errors"
	"net"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/mail"
)

// silentServer accepts, says what it is given to say, and then nothing more. It
// keeps the connection open.
func silentServer(t *testing.T, talk func(connection net.Conn)) (host, port string) {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	over := make(chan struct{})
	t.Cleanup(func() { close(over); _ = listener.Close() })
	go func() {
		for {
			connection, err := listener.Accept()
			if err != nil {
				return
			}
			go func() {
				defer connection.Close()
				if talk != nil {
					talk(connection)
				}
				<-over
			}()
		}
	}()
	host, port, _ = net.SplitHostPort(listener.Addr().String())
	return host, port
}

// answers replies to each line read with the next answer, and then stops.
func answers(greeting string, replies ...string) func(net.Conn) {
	return func(connection net.Conn) {
		_, _ = connection.Write([]byte(greeting))
		lines := bufio.NewScanner(connection)
		for _, reply := range replies {
			if !lines.Scan() {
				return
			}
			tag, _, _ := strings.Cut(lines.Text(), " ")
			_, _ = connection.Write([]byte(strings.ReplaceAll(reply, "TAG", tag)))
		}
	}
}

// A server that takes the connection and then says nothing must not hold the
// caller: a run's time limit and Cancel both end its context, and without either
// there is a limit of its own. The IMAP client reads mail for every trigger of the
// installation one after another, so one silent server would stop them all.
func TestASilentMailServerIsNotWaitedForForever(t *testing.T) {
	certificate := selfSignedCert(t)
	send := func(secure bool) func(context.Context, string, string) error {
		return func(ctx context.Context, host, port string) error {
			return mail.Send(ctx, mail.SMTPSettings{Host: host, Port: port, Secure: secure, InsecureCerts: true, From: "ops@example.test",
				Recipients: []string{"alice@example.test"}, Message: textMessage("alice@example.test"), Policy: loopbackPolicy()})
		}
	}
	read := func(secure bool) func(context.Context, string, string) error {
		return func(ctx context.Context, host, port string) error {
			client, err := mail.DialIMAP(ctx, mail.IMAPSettings{Host: host, Port: port, Secure: secure, InsecureCerts: true,
				User: "ops", Password: "secret", Policy: loopbackPolicy()})
			if err != nil {
				return err
			}
			defer client.Close()
			if _, err := client.Select("INBOX"); err != nil {
				return err
			}
			_, err = client.FetchMessage(1)
			return err
		}
	}
	overTLS := func(connection net.Conn) {
		_ = tls.Server(connection, &tls.Config{Certificates: []tls.Certificate{certificate}}).Handshake()
	}
	cases := map[string]struct {
		talk func(net.Conn)
		call func(context.Context, string, string) error
	}{
		"SMTP says nothing":                     {nil, send(false)},
		"SMTP says nothing to a TLS handshake":  {nil, send(true)},
		"SMTP says nothing after TLS":           {overTLS, send(true)},
		"SMTP stops at the STARTTLS handshake":  {answers("220 hi\r\n", "250-hi\r\n250 STARTTLS\r\n", "220 go\r\n"), send(false)},
		"SMTP stops at the sender":              {answers("220 hi\r\n", "250 hi\r\n"), send(false)},
		"SMTP stops at the message":             {answers("220 hi\r\n", "250 hi\r\n", "250 ok\r\n", "250 ok\r\n"), send(false)},
		"IMAP says nothing":                     {nil, read(false)},
		"IMAP says nothing to a TLS handshake":  {nil, read(true)},
		"IMAP stops at the login":               {answers("* OK hi\r\n"), read(false)},
		"IMAP stops in the middle of a message": {answers("* OK hi\r\n", "TAG OK in\r\n", "TAG OK open\r\n", "* 1 FETCH (UID 1 BODY[] {500}\r\nSubject: half"), read(false)},
	}
	within := func(t *testing.T, name string, call func() error, want error) {
		t.Helper()
		done := make(chan error, 1)
		go func() { done <- call() }()
		select {
		case err := <-done:
			if !errors.Is(err, want) {
				t.Errorf("%s: error = %v, want %v", name, err, want)
			}
		case <-time.After(10 * time.Second):
			t.Errorf("%s: still waiting after ten seconds", name)
		}
	}
	for name, test := range cases {
		t.Run(name, func(t *testing.T) {
			host, port := silentServer(t, test.talk)

			ctx, cancel := context.WithCancel(context.Background())
			time.AfterFunc(200*time.Millisecond, cancel)
			within(t, "cancelled", func() error { return test.call(ctx, host, port) }, context.Canceled)

			ctx, cancel = context.WithTimeout(context.Background(), 200*time.Millisecond)
			defer cancel()
			within(t, "out of time", func() error { return test.call(ctx, host, port) }, context.DeadlineExceeded)

			defer mail.SetSilenceLimitForTest(200 * time.Millisecond)()
			within(t, "silent", func() error { return test.call(context.Background(), host, port) }, os.ErrDeadlineExceeded)
		})
	}
}

// Once the message is out, a server gets longer: it may still deliver a message
// that the caller has given up on, who would then send it twice.
func TestAServerThatThinksAboutAMessageIsWaitedFor(t *testing.T) {
	defer mail.SetSilenceLimitForTest(300 * time.Millisecond)()
	host, port := silentServer(t, func(connection net.Conn) {
		answers("220 hi\r\n", "250 hi\r\n", "250 ok\r\n", "250 ok\r\n", "354 go\r\n")(connection)
		time.Sleep(time.Second)
		_, _ = connection.Write([]byte("250 queued\r\n221 bye\r\n"))
	})
	if err := mail.Send(context.Background(), mail.SMTPSettings{Host: host, Port: port, From: "ops@example.test",
		Recipients: []string{"alice@example.test"}, Message: textMessage("alice@example.test"), Policy: loopbackPolicy()}); err != nil {
		t.Errorf("Send() error = %v, want the message sent", err)
	}
}

// The size a server announces is its word. Memory is set aside for what arrives.
func TestAnAnnouncedSizeIsNotBelieved(t *testing.T) {
	host, port := silentServer(t, answers("* OK hi\r\n", "TAG OK in\r\n", "* 1 FETCH (UID 1 BODY[] {99999999999}\r\n"))
	client, err := mail.DialIMAP(context.Background(), mail.IMAPSettings{Host: host, Port: port, User: "ops", Password: "secret", Policy: loopbackPolicy()})
	if err != nil {
		t.Fatalf("DialIMAP() error = %v", err)
	}
	defer client.Close()
	if _, err := client.FetchMessage(1); err == nil || !strings.Contains(err.Error(), "announced") {
		t.Errorf("FetchMessage() error = %v, want the size refused", err)
	}
}
