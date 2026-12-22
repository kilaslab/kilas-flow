//go:build linux

package codingagent

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// provider plays the hosts a subscription's program calls, over TLS, so what is
// checked is what the program itself does with a sign-in: where it goes, what
// it sends there and what it writes back.
type provider struct {
	*httptest.Server
	bundle string
	mu     sync.Mutex
	seen   []string
}

func newProvider(t *testing.T, model http.HandlerFunc) *provider {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "KilasFlow test"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature,
		DNSNames: []string{"api.anthropic.com", "platform.claude.com", "chatgpt.com", "auth.openai.com"},
	}
	raw, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	made := &provider{bundle: filepath.Join(t.TempDir(), "ca", "ca.pem")}
	writeFile(t, made.bundle, string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: raw})))
	made.Server = httptest.NewUnstartedServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		made.mu.Lock()
		made.seen = append(made.seen, fmt.Sprintf("%s%s %s", request.Host, request.URL.Path, request.Header.Get("Authorization")+request.Header.Get("X-Api-Key")))
		made.mu.Unlock()
		switch {
		case strings.HasSuffix(request.URL.Path, "/oauth/token"):
			body, _ := io.ReadAll(request.Body)
			if !strings.Contains(string(body), "old-refresh") {
				http.Error(writer, "{}", http.StatusBadRequest)
				return
			}
			writer.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(writer).Encode(map[string]any{
				"access_token": newAccess, "refresh_token": "new-refresh-token-not-a-real-one", "expires_in": 28800, "token_type": "Bearer", "scope": "user:inference user:profile",
			})
		case strings.HasSuffix(request.URL.Path, "/messages"), strings.HasSuffix(request.URL.Path, "/responses"):
			model(writer, request)
		default:
			writer.Header().Set("Content-Type", "application/json")
			_, _ = writer.Write([]byte("{}"))
		}
	}))
	made.TLS = &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{raw}, PrivateKey: key}}}
	made.StartTLS()
	t.Cleanup(made.Close)
	return made
}

func (provider *provider) calls() string {
	provider.mu.Lock()
	defer provider.mu.Unlock()
	return strings.Join(provider.seen, "\n")
}

// answers is OpenAI's streaming Responses API, saying one thing.
func answers(text string) http.HandlerFunc {
	return func(writer http.ResponseWriter, _ *http.Request) {
		type object = map[string]any
		writer.Header().Set("Content-Type", "text/event-stream")
		item := object{"id": "msg_1", "type": "message", "role": "assistant", "status": "completed", "content": []any{object{"type": "output_text", "text": text, "annotations": []any{}}}}
		for _, event := range []object{
			{"type": "response.created", "response": object{"id": "r", "created_at": 1, "model": "m", "output": []any{}}},
			{"type": "response.output_item.added", "output_index": 0, "item": object{"id": "msg_1", "type": "message", "role": "assistant", "content": []any{}}},
			{"type": "response.output_text.delta", "item_id": "msg_1", "output_index": 0, "content_index": 0, "delta": text},
			{"type": "response.output_item.done", "output_index": 0, "item": item},
			{"type": "response.completed", "response": object{"id": "r", "created_at": 1, "model": "m", "output": []any{item},
				"usage": object{"input_tokens": 10, "output_tokens": 5, "input_tokens_details": object{"cached_tokens": 0}, "output_tokens_details": object{"reasoning_tokens": 0}}}},
		} {
			encoded, _ := json.Marshal(event)
			_, _ = fmt.Fprintf(writer, "event: %s\ndata: %s\n\n", event["type"], encoded)
		}
	}
}

func TestRealSubscriptions(t *testing.T) {
	programs := realAgents(t)
	setup := func(t *testing.T, agent Agent, model http.HandlerFunc, change func(*Options)) (*Local, *provider, Request, string) {
		if programs[agent] == "" {
			t.Skipf("no %s here", agent.Label())
		}
		server := newProvider(t, model)
		t.Setenv("SSL_CERT_FILE", server.bundle)
		t.Setenv("NODE_EXTRA_CA_CERTS", server.bundle)
		options := testOptions(t)
		root := filepath.Join(t.TempDir(), "login")
		options.Programs = map[Agent]string{agent: programs[agent]}
		options.ReadPaths = []string{filepath.Dir(server.bundle)}
		options.SignIn = SignIn{Tenant: "default", MaxPermission: PermissionFull, Root: root}
		if change != nil {
			change(&options)
		}
		local := newTestLocal(t, options)
		// Every host is the one above. The tunnel in between is the real one.
		local.transport.dial = func(ctx context.Context, network, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, network, server.Listener.Addr().String())
		}
		kind, name := ProviderClaude, "claude-sonnet-5-6"
		if agent == OpenCode {
			kind, name = ProviderChatGPT, "gpt-5.5"
		}
		return local, server, Request{
			Tenant: "default", Agent: agent, Model: name, Prompt: "Do the work.", Folder: "work",
			Permission: PermissionReadOnly, Provider: Provider{Kind: kind},
		}, root
	}
	claudeModel := func(steps ...step) http.HandlerFunc {
		scripted := &modelServer{steps: steps}
		return scripted.serve
	}

	t.Run("Claude Code with a setup token", func(t *testing.T) {
		local, server, request, _ := setup(t, ClaudeCode, claudeModel(step{Text: "Done"}), func(options *Options) { options.SignIn.ClaudeToken = setupToken })
		result, err := local.Run(t.Context(), request, nil)
		if err != nil || result.Text != "Done" {
			t.Fatalf("result = %+v, %v\n%s", result, err, server.calls())
		}
		if !strings.Contains(server.calls(), "api.anthropic.com/v1/messages Bearer "+setupToken) {
			t.Errorf("calls:\n%s", server.calls())
		}
	})

	t.Run("Claude Code renews the owner's sign-in", func(t *testing.T) {
		local, server, request, root := setup(t, ClaudeCode, claudeModel(step{Text: "Done"}), nil)
		file := filepath.Join(root, "claude", claudeCredentials)
		writeFile(t, file, `{"claudeAiOauth":{"accessToken":"`+oldAccess+`","refreshToken":"old-refresh-token-not-a-real-one","expiresAt":1000,"scopes":["user:inference","user:profile"],"subscriptionType":"max"}}`)
		for range 2 {
			result, err := local.Run(t.Context(), request, nil)
			if err != nil || result.Text != "Done" {
				t.Fatalf("result = %+v, %v\n%s", result, err, server.calls())
			}
		}
		if kept := contentOf(t, file); !strings.Contains(kept, newAccess) || !strings.Contains(kept, "new-refresh-token") {
			t.Errorf("the renewed sign-in was not kept: %s", kept)
		}
		calls := server.calls()
		if strings.Count(calls, "platform.claude.com/v1/oauth/token") != 1 || !strings.Contains(calls, "/v1/messages Bearer "+newAccess) {
			t.Errorf("calls:\n%s", calls)
		}
	})

	t.Run("Claude Code's commands do not see the sign-in in their environment", func(t *testing.T) {
		local, server, request, _ := setup(t, ClaudeCode,
			claudeModel(step{Tool: "Bash", Input: map[string]any{"command": "env > seen.txt; echo ran >> seen.txt", "description": "x"}}, step{Text: "Done"}),
			func(options *Options) { options.SignIn.ClaudeToken = setupToken })
		request.Permission = PermissionFull
		result, err := local.Run(t.Context(), request, nil)
		if err != nil || len(result.ChangedFiles) != 1 {
			t.Fatalf("result = %+v, %v\n%s", result, err, server.calls())
		}
		seen := contentOf(t, filepath.Join(local.options.Workspaces, "default", "work", "seen.txt"))
		if !strings.Contains(seen, "ran") || strings.Contains(seen, setupToken) {
			t.Errorf("a command saw:\n%s", seen)
		}
	})

	t.Run("OpenCode renews the owner's ChatGPT sign-in", func(t *testing.T) {
		local, server, request, root := setup(t, OpenCode, answers("Done"), nil)
		file := filepath.Join(root, "opencode", "auth.json")
		writeFile(t, file, `{"openai":{"type":"oauth","access":"`+oldAccess+`","refresh":"old-refresh-token-not-a-real-one","expires":1000,"accountId":"acc_1"}}`)
		result, err := local.Run(t.Context(), request, nil)
		if err != nil || result.Text != "Done" {
			t.Fatalf("result = %+v, %v\n%s", result, err, server.calls())
		}
		if kept := contentOf(t, file); !strings.Contains(kept, newAccess) {
			t.Errorf("the renewed sign-in was not kept: %s", kept)
		}
		if !strings.Contains(server.calls(), "chatgpt.com/backend-api/codex/responses Bearer "+newAccess) {
			t.Errorf("calls:\n%s", server.calls())
		}
		// And goes on with the conversation.
		request.SessionID = result.SessionID
		if _, err := local.Run(t.Context(), request, nil); err != nil {
			t.Error(err)
		}
	})
}
