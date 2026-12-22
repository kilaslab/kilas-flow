package codingagent

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// Conversation is one the workflow keeps, in a memory node, rather than one a
// session names. The agent's own session holds far more than the words of it:
// what it read, ran and changed. So a run goes on with the session of the last
// run when that session is still what the conversation says, and otherwise
// starts a new one that is told what was said.
type Conversation struct {
	// Key names the conversation in its tenant: the workflow and the memory
	// node's session key, put through a hash.
	Key string `json:"key"`
	// Turns is what was said, oldest first.
	Turns []Turn `json:"turns,omitempty"`
}

// Turn is one thing said.
type Turn struct {
	// Role is TurnUser or TurnAgent.
	Role string `json:"role"`
	Text string `json:"text"`
}

// The two sides of a conversation.
const (
	TurnUser  = "user"
	TurnAgent = "assistant"
)

// ConversationKey names a workflow's conversation.
func ConversationKey(workflow, key string) string {
	sum := sha256.Sum256([]byte(workflow + "\x00" + key))
	return hex.EncodeToString(sum[:])
}

const (
	maxTurnsBytes = 512 << 10
	// maxRetoldBytes is how much of a conversation a new session is told.
	maxRetoldBytes = 128 << 10
)

var conversationKeyPattern = regexp.MustCompile(`^[0-9a-f]{64}$`)

func (request Request) checkConversation() error {
	talk := request.Conversation
	if talk == nil {
		return nil
	}
	if !conversationKeyPattern.MatchString(talk.Key) {
		return failf(CodeRefused, "the conversation has no key")
	}
	if request.SessionID != "" {
		return failf(CodeRefused, "a run goes on with a session or with the connected memory, and not both; empty Continue Session, or disconnect the memory")
	}
	size := 0
	for _, turn := range talk.Turns {
		if turn.Role != TurnUser && turn.Role != TurnAgent {
			return failf(CodeRefused, "the conversation has a turn that is neither side's")
		}
		size += len(turn.Text)
	}
	if size > maxTurnsBytes {
		return failf(CodeRefused, "the conversation is larger than %d KiB", maxTurnsBytes>>10)
	}
	return nil
}

// NewestTurns drops the oldest turns until what is left fits a request.
func NewestTurns(turns []Turn) []Turn { return newest(turns, maxTurnsBytes) }

func newest(turns []Turn, limit int) []Turn {
	size, from := 0, len(turns)
	for from > 0 && size+len(turns[from-1].Text) <= limit {
		from--
		size += len(turns[from].Text)
	}
	return turns[from:]
}

// exchange is what a run leaves in the conversation, as a short value the next
// run can compare.
func exchange(asked, answered string) string {
	encoded, _ := json.Marshal([]string{strings.TrimSpace(asked), strings.TrimSpace(answered)})
	sum := sha256.Sum256(encoded)
	return hex.EncodeToString(sum[:])
}

// last is the exchange the conversation ends with.
func (talk Conversation) last() string {
	count := len(talk.Turns)
	if count < 2 || talk.Turns[count-2].Role != TurnUser || talk.Turns[count-1].Role != TurnAgent {
		return ""
	}
	return exchange(talk.Turns[count-2].Text, talk.Turns[count-1].Text)
}

// Holds reports whether the conversation has an exchange already.
func (talk Conversation) Holds(asked, answered string) bool {
	for index := 1; index < len(talk.Turns); index++ {
		if talk.Turns[index-1].Role == TurnUser && talk.Turns[index].Role == TurnAgent &&
			exchange(talk.Turns[index-1].Text, talk.Turns[index].Text) == exchange(asked, answered) {
			return true
		}
	}
	return false
}

// retold is the prompt of a run whose session was not there for the
// conversation.
func (talk Conversation) retold(prompt string) string {
	turns := newest(talk.Turns, maxRetoldBytes)
	if len(turns) == 0 {
		return prompt
	}
	var out strings.Builder
	out.WriteString("This goes on with an earlier conversation. What was said, oldest first, as JSON lines:\n\n")
	for _, turn := range turns {
		encoded, _ := json.Marshal(turn)
		out.Write(encoded)
		out.WriteByte('\n')
	}
	out.WriteString("\nWhat is asked now:\n\n")
	out.WriteString(prompt)
	return out.String()
}

// thread is the session a conversation was last in, and what it ended with.
type thread struct {
	Session  string `json:"session"`
	Exchange string `json:"exchange"`
}

// threadPath is where a conversation's thread is noted: one for each agent and
// folder, since a session belongs to both.
func (store *store) threadPath(tenant, key string, agent Agent, folder string) string {
	sum := sha256.Sum256([]byte(key + "\x00" + string(agent) + "\x00" + folder))
	return filepath.Join(store.state, "threads", tenant, hex.EncodeToString(sum[:]))
}

// continues finds the session to go on with, or nothing.
func (store *store) continues(request Request) string {
	talk := request.Conversation
	if talk == nil {
		return ""
	}
	raw, err := os.ReadFile(store.threadPath(request.Tenant, talk.Key, request.Agent, request.Folder))
	var known thread
	if err != nil || json.Unmarshal(raw, &known) != nil || !sessionPattern.MatchString(known.Session) ||
		known.Exchange == "" || known.Exchange != talk.last() {
		return ""
	}
	return known.Session
}

// keep notes the session a conversation is in now.
func (store *store) keep(request Request, session, answered string) error {
	if request.Conversation == nil {
		return nil
	}
	path := store.threadPath(request.Tenant, request.Conversation.Key, request.Agent, request.Folder)
	encoded, err := json.Marshal(thread{Session: session, Exchange: exchange(request.Prompt, answered)})
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	pending := path + ".new"
	if err := os.WriteFile(pending, encoded, 0o600); err != nil {
		return err
	}
	return os.Rename(pending, path)
}
