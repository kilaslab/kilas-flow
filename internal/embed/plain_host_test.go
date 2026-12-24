package embed_test

import (
	"testing"

	"github.com/kilaslab/kilas-flow/internal/embed"
)

func TestAPlainHostReadsTheSameToEverybody(t *testing.T) {
	for host, want := range map[string]bool{
		"claude.ai": true, "CLAUDE.AI:443": true, "localhost:3000": true, "127.0.0.1": true, "[::1]:8080": true, "xn--clude-3qa.ai": true,
		"": false, ".": false, "claude.ai.": false, "claude..ai": false, "clаude.ai": false, "claude_ai.example": false, "claude.ai,evil.example": false,
		"claude.ai;evil.example": false, "claude.ai:": false, "claude.ai:https": false, "claude.ai:0": false, "claude.ai:70000": false, "claude.ai:+80": false,
		"[::1%eth0]": false, "[127.0.0.1]": false, "[claude.ai]": false, "[::1": false, "::1": false, "*.claude.ai": false, "!$&'()": false,
	} {
		if got := embed.IsPlainHost(host); got != want {
			t.Errorf("IsPlainHost(%q) = %t, want %t", host, got, want)
		}
	}
}
