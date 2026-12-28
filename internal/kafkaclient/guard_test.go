package kafkaclient

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"fmt"
	"log/slog"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/twmb/franz-go/pkg/kerr"
	"github.com/twmb/franz-go/pkg/kfake"
	"github.com/twmb/franz-go/pkg/kgo"
	"github.com/twmb/franz-go/pkg/kmsg"
	"github.com/twmb/franz-go/pkg/sasl/plain"

	"github.com/kilaslab/kilas-flow/internal/kafkaclient/kafkatest"
	"github.com/kilaslab/kilas-flow/internal/safehttp"
	"github.com/kilaslab/kilas-flow/internal/triggerproblem"
)

func TestTheListOfBrokersIsReadAsPeopleWriteIt(t *testing.T) {
	t.Parallel()
	for list, want := range map[string]string{
		"a:9092":                      "a:9092",
		" a:1 , b:2,\nc.example:3, ":  "a:1 b:2 c.example:3",
		"kafka.example":               "kafka.example:9092",
		"10.0.0.1, [::1]:9093, ::1":   "10.0.0.1:9092 [::1]:9093 [::1]:9092",
		"":                            "error",
		" , ":                         "error",
		"a:0":                         "error",
		"a:99999":                     "error",
		"a:b:c":                       "error",
		"kafka://a:9092":              "error",
		"user@a:9092":                 "error",
		":9092":                       "error",
		strings.Repeat("a:1,", 51):    "error",
		"kafka.example:9092/path,b:1": "error",
	} {
		brokers, err := ParseBrokers(list)
		got := strings.Join(brokers, " ")
		if err != nil {
			got = "error"
		}
		if got != want {
			t.Errorf("ParseBrokers(%q) = %q (%v), want %q", list, got, err, want)
		}
	}
}

func TestTheWholeListOfBrokersIsHeldToTheScopeBeforeAnythingIsDialled(t *testing.T) {
	t.Parallel()
	on := fakeCluster(t)
	settings := on.settings()
	settings.Brokers = on.Brokers + ",elsewhere.example:9092"
	settings.AllowedHost = func(host string) bool { return host == "127.0.0.1" }
	settings.LookupIP = func(context.Context, string) ([]net.IP, error) {
		t.Error("a list with a broker outside the scope was dialled")
		return nil, errors.New("no")
	}
	if err := Ping(context.Background(), settings); !errors.Is(err, safehttp.ErrBlocked) || !strings.Contains(err.Error(), "elsewhere.example") {
		t.Errorf("Ping = %v, want a refusal that names the broker", err)
	}
	settings = on.settings()
	settings.Policy.AllowedHosts = []string{"kafka.example"}
	if err := Ping(context.Background(), settings); !errors.Is(err, safehttp.ErrBlocked) {
		t.Errorf("Ping past the deployment's hosts = %v", err)
	}
}

func TestABrokerIsHeldToThePolicyOnTheAddressItResolvesTo(t *testing.T) {
	t.Parallel()
	for name, settings := range map[string]Settings{
		"loopback":        {Brokers: "127.0.0.1:9092"},
		"metadata":        {Brokers: "169.254.169.254:80"},
		"a private name":  {Brokers: "kafka.example:9092", LookupIP: answering("10.1.2.3")},
		"one of two":      {Brokers: "kafka.example:9092", LookupIP: answering("93.184.215.14", "192.168.0.1")},
		"the second seed": {Brokers: "10.0.0.8:9092,127.0.0.1:9093"},
	} {
		began := time.Now()
		if err := Ping(context.Background(), settings); !errors.Is(err, safehttp.ErrBlocked) {
			t.Errorf("%s: Ping = %v, want it refused", name, err)
		}
		if took := time.Since(began); took > 10*time.Second {
			t.Errorf("%s: refused only after %s", name, took)
		}
	}
}

func answering(addresses ...string) func(context.Context, string) ([]net.IP, error) {
	return func(context.Context, string) ([]net.IP, error) {
		ips := []net.IP{}
		for _, address := range addresses {
			ips = append(ips, net.ParseIP(address))
		}
		return ips, nil
	}
}

// The addresses a cluster hands out are its own choice. advertise makes the
// in-memory one name another host for every broker.
func advertise(fake *kfake.Cluster, host string) {
	fake.ControlKey(int16(kmsg.FindCoordinator), func(request kmsg.Request) (kmsg.Response, error, bool) {
		fake.KeepControl()
		asked := request.(*kmsg.FindCoordinatorRequest)
		response := asked.ResponseKind().(*kmsg.FindCoordinatorResponse)
		for _, key := range asked.CoordinatorKeys {
			coordinator := kmsg.NewFindCoordinatorResponseCoordinator()
			coordinator.Key, coordinator.NodeID, coordinator.Host, coordinator.Port = key, 0, host, 9092
			response.Coordinators = append(response.Coordinators, coordinator)
		}
		response.NodeID, response.Host, response.Port = 0, host, 9092
		return response, nil, true
	})
	fake.ControlKey(int16(kmsg.Metadata), func(request kmsg.Request) (kmsg.Response, error, bool) {
		fake.KeepControl()
		asked := request.(*kmsg.MetadataRequest)
		response := asked.ResponseKind().(*kmsg.MetadataResponse)
		broker := kmsg.NewMetadataResponseBroker()
		broker.NodeID, broker.Host, broker.Port = 0, host, 9092
		response.Brokers = append(response.Brokers, broker)
		for _, wanted := range asked.Topics {
			topic := kmsg.NewMetadataResponseTopic()
			topic.Topic, topic.TopicID = wanted.Topic, [16]byte{1}
			partition := kmsg.NewMetadataResponseTopicPartition()
			topic.Partitions = append(topic.Partitions, partition)
			response.Topics = append(response.Topics, topic)
		}
		return response, nil, true
	})
}

func TestABrokerTheClusterAdvertisesIsHeldToThePolicyAndTheScopeToo(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct {
		advertised string
		narrow     func(*Settings)
		blocked    bool
	}{
		"a private address": {"10.20.30.40", func(settings *Settings) {
			settings.Policy.AllowPrivateNetworks = false
			settings.Policy.AllowedPrivateEndpoints = strings.Split(settings.Brokers, ",")
		}, true},
		"a name with a private address": {"inside.example", func(settings *Settings) {
			settings.Policy.AllowPrivateNetworks = false
			settings.Policy.AllowedPrivateEndpoints = strings.Split(settings.Brokers, ",")
			settings.LookupIP = func(_ context.Context, host string) ([]net.IP, error) {
				if host == "inside.example" {
					return []net.IP{net.ParseIP("169.254.169.254")}, nil
				}
				return []net.IP{net.ParseIP(host)}, nil
			}
		}, true},
		"outside the allowed domains": {"127.0.0.2", func(settings *Settings) {
			settings.AllowedHost = func(host string) bool { return host == "127.0.0.1" }
		}, true},
		"a name nobody can resolve": {"kafka", func(settings *Settings) {
			settings.LookupIP = func(_ context.Context, host string) ([]net.IP, error) {
				if host == "kafka" {
					return nil, errors.New("no such host")
				}
				return []net.IP{net.ParseIP(host)}, nil
			}
		}, false},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			fake := startFake(t, kfake.NumBrokers(1))
			advertise(fake, test.advertised)
			settings := settingsFor(strings.Join(fake.ListenAddrs(), ","))
			test.narrow(&settings)
			err := begin(t, settings, Subscription{Topic: "orders", Group: "g"}, newTaker().store).failed()
			if err == nil || errors.Is(err, safehttp.ErrBlocked) != test.blocked ||
				!strings.Contains(err.Error(), test.advertised) || !strings.Contains(err.Error(), "advertises") {
				t.Errorf("Consume = %v, want it to name the advertised broker", err)
			}
		})
	}
}

// A cluster that starts to advertise a forbidden address while the trigger
// consumes ends the subscription at once instead of being tried for ever.
func TestAForbiddenBrokerThatAppearsLaterEndsTheSubscription(t *testing.T) {
	t.Parallel()
	fake := startFake(t, kfake.NumBrokers(1))
	on := newCluster(t, strings.Join(fake.ListenAddrs(), ","))
	topic := on.Topic(1)
	settings := on.settings()
	settings.Policy.AllowPrivateNetworks = false
	settings.Policy.AllowedPrivateEndpoints = fake.ListenAddrs()
	running := begin(t, settings, Subscription{Topic: topic, Group: "g"}, newTaker().store).up()
	if _, _, err := fake.AddNode(-1, 0); err != nil {
		t.Fatal(err)
	}
	if err := fake.MoveTopicPartition(topic, 0, 1); err != nil {
		t.Fatal(err)
	}
	if err := running.failed(); !errors.Is(err, safehttp.ErrBlocked) {
		t.Errorf("Consume = %v, want it refused", err)
	}
}

func TestALoginIsCheckedAndItsPasswordIsNeverShown(t *testing.T) {
	t.Parallel()
	const password = "s3cret-Kafka-pass"
	fake := startFake(t, kfake.EnableSASL(), kfake.Superuser("PLAIN", "app", password),
		kfake.Superuser("SCRAM-SHA-256", "app256", password), kfake.Superuser("SCRAM-SHA-512", "app512", password))
	brokers := strings.Join(fake.ListenAddrs(), ",")
	for _, login := range []struct{ mechanism, user string }{
		{MechanismPlain, "app"}, {MechanismScramSHA256, "app256"}, {MechanismScramSHA512, "app512"},
	} {
		t.Run(login.mechanism, func(t *testing.T) {
			t.Parallel()
			checkLogin(t, brokers, login.mechanism, login.user, password)
		})
	}
}

// checkLogin tries a login right and wrong, and reads everything it left
// behind for the password.
func checkLogin(t *testing.T, brokers, mechanism, user, password string) {
	t.Helper()
	var log lockedBuffer
	settings := settingsFor(brokers)
	settings.Logger = slog.New(slog.NewTextHandler(&log, &slog.HandlerOptions{Level: slog.LevelDebug}))
	settings.Mechanism, settings.User, settings.Password = mechanism, user, password
	if err := Ping(context.Background(), settings); err != nil {
		t.Errorf("the right login = %v", err)
	}
	wrong := settings
	wrong.Password = password + "-old"
	missing := settings
	missing.Mechanism = ""
	other := settings
	other.Mechanism = map[string]string{
		MechanismPlain: MechanismScramSHA256, MechanismScramSHA256: MechanismPlain, MechanismScramSHA512: MechanismPlain,
	}[mechanism]
	for name, bad := range map[string]Settings{"a wrong password": wrong, "no login": missing, "another mechanism": other} {
		began := time.Now()
		err := Ping(context.Background(), bad)
		if err == nil {
			t.Errorf("%s was accepted", name)
			continue
		}
		if name == "no login" && (problem(err) != triggerproblem.LoginRefused || !strings.Contains(err.Error(), "turn on authentication")) {
			t.Errorf("%s = %v, told as %q", name, err, problem(err))
		}
		if name == "a wrong password" && !strings.Contains(err.Error(), "login failed") {
			t.Errorf("%s = %v, want it to say that the login failed", name, err)
		}
		if strings.Contains(err.Error(), password) {
			t.Errorf("%s: the error shows the password: %v", name, err)
		}
		if took := time.Since(began); took > 35*time.Second {
			t.Errorf("%s took %s", name, took)
		}
		if err := begin(t, bad, Subscription{Topic: "orders", Group: "g"}, newTaker().store).failed(); err == nil || strings.Contains(err.Error(), password) {
			t.Errorf("%s: Consume = %v", name, err)
		}
	}
	if strings.Contains(log.String(), password) {
		t.Errorf("the log shows the password:\n%s", log.String())
	}
}

// A cluster knows the password it was sent, and may say it back: at the first
// login, or at one after the subscription stood.
func TestAClusterThatRepeatsThePasswordDoesNotGetItIntoTheLog(t *testing.T) {
	t.Parallel()
	for name, password := range map[string]string{"plain": "s3cret-Kafka-pass", "one that is written in another way when quoted": `s3cret"Kafka\\pass`} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var log lockedBuffer
			connections := &countingListener{}
			fake := startFake(t, kfake.NumBrokers(1), kfake.ListenFn(connections.listen), kfake.EnableSASL(), kfake.Superuser("PLAIN", "app", password))
			settings := settingsFor(strings.Join(fake.ListenAddrs(), ","))
			settings.Logger = slog.New(slog.NewTextHandler(&log, &slog.HandlerOptions{Level: slog.LevelDebug}))
			settings.Mechanism, settings.User, settings.Password = MechanismPlain, "app", password
			hidden := func(what string, err error) {
				t.Helper()
				quoted := strconv.Quote(password)
				for _, form := range []string{password, quoted[1 : len(quoted)-1]} {
					if err == nil || strings.Contains(err.Error(), form) || strings.Contains(log.String(), form) {
						t.Errorf("%s = %v, and logged:\n%s", what, err, log.String())
					}
				}
			}
			var asked atomic.Int32
			on := newCluster(t, settings.Brokers, kgo.SASL(plain.Auth{User: "app", Pass: password}.AsMechanism()))
			topic := on.Topic(1)
			repeat := func(code int16) {
				fake.ControlKey(int16(kmsg.SASLAuthenticate), func(request kmsg.Request) (kmsg.Response, error, bool) {
					fake.KeepControl()
					asked.Add(1)
					response := request.ResponseKind().(*kmsg.SASLAuthenticateResponse)
					response.ErrorCode = code
					response.ErrorMessage = kmsg.StringPtr(strings.Repeat("x", 290) + " no user has the password " + password)
					return response, nil, true
				})
			}
			standing := begin(t, settings, Subscription{Topic: topic, Group: "g"}, newTaker().store,
				timing{check: 200 * time.Millisecond, patience: 3 * time.Second, session: 6 * time.Second}).up()
			repeat(kerr.SaslAuthenticationFailed.Code)
			connections.cut()
			err := standing.failed()
			if hidden("Consume that stood", err); !errors.Is(err, kerr.SaslAuthenticationFailed) {
				t.Errorf("Consume that stood = %v, want it to say that the login was refused", err)
			}
			err = Ping(context.Background(), settings)
			if hidden("Ping", err); !errors.Is(err, kerr.SaslAuthenticationFailed) {
				t.Errorf("Ping = %v", err)
			}
			hidden("Consume", begin(t, settings, Subscription{Topic: topic, Group: "g"}, newTaker().store).failed())
			// An answer that means nothing to the library.
			fake.ControlKey(int16(kmsg.SASLAuthenticate), nil)
			repeat(kerr.InvalidRequest.Code)
			hidden("Ping with another answer", Ping(context.Background(), settings))
			if asked.Load() < 3 {
				t.Errorf("the cluster was asked %d times", asked.Load())
			}
		})
	}
}

// Whatever leaves the package goes through it, also what no test above provokes.
func TestTheErrorThatLeavesHidesThePasswordAndKeepsItsKind(t *testing.T) {
	t.Parallel()
	settings := Settings{Password: "s3cret"}
	cause := fmt.Errorf("the cluster says s3cret: %w", &TopicError{Topic: "orders", Reason: "is s3cret", err: kerr.UnknownTopicOrPartition})
	err := settings.clean(cause)
	var topic *TopicError
	if strings.Contains(fmt.Sprintf("%v %+v %q", err, err, err), "s3cret") || !errors.Is(err, kerr.UnknownTopicOrPartition) || !errors.As(err, &topic) {
		t.Errorf("clean = %v", err)
	}
	if errors.Unwrap(err) != nil {
		t.Error("the error as it was can be unwrapped")
	}
	if settings.clean(nil) != nil || (Settings{}).clean(cause) != cause {
		t.Error("an error without the password was changed")
	}
}

// The logins against a real broker that asks for one.
func TestALoginIsCheckedByABroker(t *testing.T) {
	t.Parallel()
	brokers := os.Getenv("KILASFLOW_TEST_KAFKA_SASL_BROKERS")
	plain := os.Getenv("KILASFLOW_TEST_KAFKA_BROKERS")
	if brokers == "" || plain == "" {
		t.Skip("KILASFLOW_TEST_KAFKA_SASL_BROKERS is not set")
	}
	const password = "s3cret-Kafka-pass"
	checkLogin(t, brokers, MechanismPlain, "app", password)
	on := newCluster(t, plain)
	for mechanism, bits := range map[string]int{MechanismScramSHA256: 256, MechanismScramSHA512: 512} {
		user := kafkatest.Unique("app")
		on.AddUser(user, password, bits)
		// The broker answers before the new user can log in.
		fresh := settingsFor(brokers)
		fresh.Mechanism, fresh.User, fresh.Password = mechanism, user, password
		kafkatest.Eventually(t, "the new user can log in", func() bool { return Ping(context.Background(), fresh) == nil })
		checkLogin(t, brokers, mechanism, user, password)
	}
}

type lockedBuffer struct {
	mu     sync.Mutex
	buffer bytes.Buffer
}

func (locked *lockedBuffer) Write(text []byte) (int, error) {
	locked.mu.Lock()
	defer locked.mu.Unlock()
	return locked.buffer.Write(text)
}

func (locked *lockedBuffer) String() string {
	locked.mu.Lock()
	defer locked.mu.Unlock()
	return locked.buffer.String()
}

// authority issues certificates for a test.
type authority struct {
	t    *testing.T
	cert *x509.Certificate
	key  *ecdsa.PrivateKey
	pem  string
}

func newAuthority(t *testing.T) *authority {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "test authority"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign,
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	cert, _ := x509.ParseCertificate(der)
	return &authority{t: t, cert: cert, key: key, pem: string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))}
}

func (by *authority) issue(ip string) (certificate, key string) {
	private, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		by.t.Fatal(err)
	}
	template := &x509.Certificate{
		SerialNumber: big.NewInt(2), Subject: pkix.Name{CommonName: "test"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		IPAddresses: []net.IP{net.ParseIP(ip)},
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth, x509.ExtKeyUsageClientAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, template, by.cert, &private.PublicKey, by.key)
	if err != nil {
		by.t.Fatal(err)
	}
	encoded, _ := x509.MarshalPKCS8PrivateKey(private)
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})),
		string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: encoded}))
}

func TestTheCertificateIsCheckedUnlessTheCredentialSaysOtherwise(t *testing.T) {
	t.Parallel()
	issuer := newAuthority(t)
	serve := func(ip string, demand bool) string {
		certificate, key := issuer.issue(ip)
		pair, err := tls.X509KeyPair([]byte(certificate), []byte(key))
		if err != nil {
			t.Fatal(err)
		}
		config := &tls.Config{Certificates: []tls.Certificate{pair}}
		if demand {
			config.ClientAuth = tls.RequireAndVerifyClientCert
			config.ClientCAs = x509.NewCertPool()
			config.ClientCAs.AddCert(issuer.cert)
		}
		fake := startFake(t, kfake.TLS(config))
		return strings.Join(fake.ListenAddrs(), ",")
	}
	right, elsewhere, demanding := serve("127.0.0.1", false), serve("192.0.2.1", false), serve("127.0.0.1", true)
	certificate, key := issuer.issue("192.0.2.7")
	plaintext := strings.Join(startFake(t).ListenAddrs(), ",")

	for name, test := range map[string]struct {
		on     string
		change func(*Settings)
		want   string
	}{
		"an authority nobody knows":       {right, func(*Settings) {}, "certificate"},
		"its authority in the credential": {right, func(settings *Settings) { settings.CA = issuer.pem }, ""},
		"another host's certificate":      {elsewhere, func(settings *Settings) { settings.CA = issuer.pem }, "192.0.2.1"},
		"not checked":                     {elsewhere, func(settings *Settings) { settings.InsecureCerts = true }, ""},
		"a client certificate": {demanding, func(settings *Settings) {
			settings.CA, settings.Cert, settings.Key = issuer.pem, certificate, key
		}, ""},
		"no client certificate where one is asked for": {demanding, func(settings *Settings) { settings.CA = issuer.pem }, "certificate"},
		"half a client certificate":                    {demanding, func(settings *Settings) { settings.CA, settings.Cert = issuer.pem, certificate }, "matching PEM pair"},
		"no PEM":                                       {right, func(settings *Settings) { settings.CA = "not a certificate" }, "PEM"},
		"a broker without TLS":                         {plaintext, func(settings *Settings) { settings.InsecureCerts = true }, "TLS handshake"},
		"a client without TLS":                         {right, func(settings *Settings) { settings.TLS = false }, "whether SSL is on"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			settings := settingsFor(test.on)
			settings.TLS = true
			test.change(&settings)
			err := Ping(context.Background(), settings)
			switch {
			case test.want == "" && err != nil:
				t.Errorf("Ping = %v", err)
			case test.want != "" && (err == nil || !strings.Contains(err.Error(), test.want)):
				t.Errorf("Ping = %v, want an error about %q", err, test.want)
			case err != nil && strings.Contains(err.Error(), "PRIVATE KEY"):
				t.Errorf("the error shows the key: %v", err)
			}
			told := triggerproblem.TLS
			switch test.want {
			case "":
				told = triggerproblem.None
			case "PEM", "matching PEM pair":
				told = triggerproblem.CredentialUnusable
			}
			if got := problem(err); got != told {
				t.Errorf("it is told as %q, want %q: %v", got, told, err)
			}
			if name == "an authority nobody knows" && !IsLasting(err) {
				t.Errorf("%v would be tried every minute", err)
			}
		})
	}
}

// A client that ended leaves no connection and no goroutine behind, however it
// ended. Not parallel: it counts the goroutines of the whole process.
func TestNothingIsLeftBehind(t *testing.T) {
	connections := &countingListener{}
	fake := startFake(t, kfake.ListenFn(connections.listen))
	on := newCluster(t, strings.Join(fake.ListenAddrs(), ","))
	topic := on.Topic(3)
	on.Send(topic, 0, 0, 100)
	on.Admin.Close()
	kafkatest.Eventually(t, "the test's own connections", func() bool { return connections.open() == 0 })
	before := runtime.NumGoroutine()
	ran := func(name string, subscription Subscription, store func(context.Context, *kgo.Record) error, stop bool) {
		taker := newTaker()
		taker.before = func(record *kgo.Record) error {
			if store != nil {
				return store(context.Background(), record)
			}
			return nil
		}
		running := begin(t, on.settings(), subscription, taker.store)
		if stop {
			running.up().stop()
		} else if running.failed() == nil {
			t.Errorf("%s: no error", name)
		}
		kafkatest.Eventually(t, name+": every connection closed", func() bool { return connections.open() == 0 })
		kafkatest.Eventually(t, name+": every goroutine gone", func() bool { return runtime.NumGoroutine() <= before })
	}
	ran("stopped", Subscription{Topic: topic, Group: "one", FromBeginning: true}, nil, true)
	ran("failed", Subscription{Topic: topic, Group: "two", FromBeginning: true}, func(context.Context, *kgo.Record) error { return errStop }, false)
	ran("no topic", Subscription{Topic: "nowhere", Group: "three"}, nil, false)
}

type countingListener struct {
	mu      sync.Mutex
	conns   map[net.Conn]bool
	refuses bool
}

// refuse closes every connection, and each one that is opened from now on.
func (counting *countingListener) refuse() {
	counting.mu.Lock()
	counting.refuses = true
	counting.mu.Unlock()
	counting.cut()
}

func (counting *countingListener) listen(network, address string) (net.Listener, error) {
	listener, err := net.Listen(network, address)
	return &tracked{Listener: listener, by: counting}, err
}

func (counting *countingListener) open() int {
	counting.mu.Lock()
	defer counting.mu.Unlock()
	return len(counting.conns)
}

// cut ends every connection the way a network does.
func (counting *countingListener) cut() {
	counting.mu.Lock()
	defer counting.mu.Unlock()
	for conn := range counting.conns {
		_ = conn.(*trackedConn).Conn.Close()
	}
}

type tracked struct {
	net.Listener
	by *countingListener
}

func (listener *tracked) Accept() (net.Conn, error) {
	accepted, err := listener.Listener.Accept()
	if err != nil {
		return nil, err
	}
	conn := &trackedConn{Conn: accepted, by: listener.by}
	conn.by.mu.Lock()
	defer conn.by.mu.Unlock()
	if conn.by.conns == nil {
		conn.by.conns = map[net.Conn]bool{}
	}
	conn.by.conns[conn] = true
	if conn.by.refuses {
		_ = accepted.Close()
	}
	return conn, nil
}

type trackedConn struct {
	net.Conn
	by *countingListener
}

func (conn *trackedConn) Close() error {
	conn.by.mu.Lock()
	delete(conn.by.conns, conn)
	conn.by.mu.Unlock()
	return conn.Conn.Close()
}

func TestAConnectionThatIsCutIsOpenedAgain(t *testing.T) {
	t.Parallel()
	connections := &countingListener{}
	fake := startFake(t, kfake.ListenFn(connections.listen))
	on := newCluster(t, strings.Join(fake.ListenAddrs(), ","))
	topic := on.Topic(3)
	taker := newTaker()
	running := begin(t, on.settings(), Subscription{Topic: topic, Group: "g"}, taker.store).up()
	for round := range 10 {
		for partition := range int32(3) {
			on.Send(topic, partition, round*20, 20)
		}
		connections.cut()
		time.Sleep(50 * time.Millisecond)
	}
	kafkatest.Eventually(t, "600 records", func() bool { return taker.count() >= 600 })
	running.stop()
	for partition := range int32(3) {
		// A record comes twice when the connection went between storing it and
		// its commit, and the group had to be joined again. None is missing.
		next := int64(0)
		for _, offset := range taker.offsets[partition] {
			if offset > next {
				t.Fatalf("partition %d: offset %d came after %d", partition, offset, next-1)
			}
			next = offset + 1
		}
		if next != 200 {
			t.Errorf("partition %d ended before offset %d", partition, next)
		}
	}
}

func TestABrokerThatStaysAwayEndsTheSubscription(t *testing.T) {
	t.Parallel()
	fake := startFake(t)
	on := newCluster(t, strings.Join(fake.ListenAddrs(), ","))
	topic := on.Topic(1)
	var log lockedBuffer
	settings := on.settings()
	settings.Logger = slog.New(slog.NewTextHandler(&log, nil))
	running := begin(t, settings, Subscription{Topic: topic, Group: "g"}, newTaker().store,
		timing{check: 200 * time.Millisecond, patience: 6 * time.Second, session: defaultTiming.session}).up()
	on.Admin.Close()
	fake.Close()
	began := time.Now()
	err := running.failed()
	if err == nil || !strings.Contains(err.Error(), "cannot be reached") {
		t.Errorf("Consume = %v, want it to say which broker cannot be reached", err)
	}
	if took := time.Since(began); took < 5*time.Second {
		t.Errorf("given up after %s: a broker that restarts takes longer", took)
	}
	if lines := strings.Count(log.String(), "\n"); lines > 20 {
		t.Errorf("%d lines were logged about one broker:\n%s", lines, log.String())
	}
}

// What a load balancer does whose brokers are gone.
func TestAnAddressThatClosesEveryConnectionEndsTheSubscription(t *testing.T) {
	t.Parallel()
	connections := &countingListener{}
	fake := startFake(t, kfake.NumBrokers(1), kfake.ListenFn(connections.listen))
	on := newCluster(t, strings.Join(fake.ListenAddrs(), ","))
	running := begin(t, on.settings(), Subscription{Topic: on.Topic(1), Group: "g"}, newTaker().store,
		timing{check: 200 * time.Millisecond, patience: 4 * time.Second, session: 6 * time.Second}).up()
	on.Admin.Close()
	connections.refuse()
	began := time.Now()
	err := running.failed()
	if err == nil || !strings.Contains(err.Error(), "does not answer as a Kafka broker does") {
		t.Errorf("Consume = %v, want it to say that nothing answers", err)
	}
	if took := time.Since(began); took < 3*time.Second {
		t.Errorf("given up after %s: a broker that restarts takes longer", took)
	}
}

// expired is a context in the moment between its deadline and its end.
type expired struct{ context.Context }

func (expired) Deadline() (time.Time, bool) { return time.Now().Add(-time.Millisecond), true }

func TestADialTheClientGaveUpOnSaysNothingAboutTheBroker(t *testing.T) {
	t.Parallel()
	on := newCluster(t, strings.Join(startFake(t).ListenAddrs(), ","))
	guard, err := newGuard(on.settings())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := guard.dial(expired{t.Context()}, "tcp", guard.seeds[0]); err == nil {
		t.Fatal("dialled after the deadline")
	}
	if failure := guard.lastFailure(); failure != nil {
		t.Errorf("the broker is blamed: %v", failure)
	}
}

// One broker is asked about the group, and it alone is broken: the topic is
// there, and nothing would ever be consumed.
func TestACoordinatorThatNeverAnswersEndsTheSubscription(t *testing.T) {
	t.Parallel()
	fake := startFake(t, kfake.NumBrokers(1))
	on := newCluster(t, strings.Join(fake.ListenAddrs(), ","))
	topic := on.Topic(1)
	fake.ControlKey(int16(kmsg.JoinGroup), func(request kmsg.Request) (kmsg.Response, error, bool) {
		fake.KeepControl()
		return nil, errors.New("the connection breaks"), true
	})
	err := begin(t, on.settings(), Subscription{Topic: topic, Group: "g"}, newTaker().store,
		timing{check: 200 * time.Millisecond, patience: 2 * time.Second, session: 6 * time.Second}).failed()
	if err == nil || !strings.Contains(err.Error(), "coordinator") || !strings.Contains(err.Error(), `"g"`) {
		t.Errorf("Consume = %v, want it to name the group", err)
	}
}

// A name with several addresses, of which the first drops every packet.
func TestAnAddressThatDropsPacketsLeavesTimeForTheNext(t *testing.T) {
	t.Parallel()
	silent, answers := net.ParseIP("192.0.2.1"), net.ParseIP("192.0.2.2")
	var tried []string
	dial := func(ctx context.Context, _, address string) (net.Conn, error) {
		tried = append(tried, address)
		if address == "192.0.2.2:9092" {
			here, _ := net.Pipe()
			return here, nil
		}
		<-ctx.Done()
		return nil, errors.New("nobody answers at " + address)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*leastDial)
	defer cancel()
	connection, err := dialFirst(ctx, []net.IP{silent, answers}, "9092", dial)
	if err != nil || len(tried) != 2 {
		t.Fatalf("dialFirst = %v after %v, want the address that answers", err, tried)
	}
	_ = connection.Close()
	short, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if _, err := dialFirst(short, []net.IP{silent, silent}, "9092", dial); err == nil || !strings.Contains(err.Error(), "192.0.2.1") {
		t.Errorf("dialFirst = %v, want it to say who does not answer", err)
	}
}

// Somebody waits for the answer of a credential test.
func TestAnAddressThatIsNoBrokerIsToldSoon(t *testing.T) {
	t.Parallel()
	website := httptest.NewServer(http.NotFoundHandler())
	t.Cleanup(website.Close)
	silent, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = silent.Close() })
	for name, test := range map[string]struct {
		address, want string
		told          triggerproblem.Code
	}{
		// A port that was free a moment ago can belong to another test by now.
		"nobody listens": {"127.0.0.1:1", "cannot be reached", triggerproblem.Unreachable},
		// It waits for the end of a line that never comes.
		"a website": {strings.TrimPrefix(website.URL, "http://"), "does not answer as a Kafka broker does", triggerproblem.Timeout},
		"no answer": {silent.Addr().String(), "does not answer as a Kafka broker does", triggerproblem.Timeout},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			began := time.Now()
			err := Ping(context.Background(), settingsFor(test.address))
			if err == nil || !strings.Contains(err.Error(), test.want) || !strings.Contains(err.Error(), test.address) {
				t.Errorf("Ping = %v, want %q", err, test.want)
			}
			if got := problem(err); got != test.told {
				t.Errorf("it is told as %q, want %q: %v", got, test.told, err)
			}
			if took := time.Since(began); took > setupTimeout {
				t.Errorf("Ping took %s", took)
			}
		})
	}
}
