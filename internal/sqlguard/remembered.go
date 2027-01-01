package sqlguard

import (
	"crypto/sha256"
	"sync"
)

// remembered keeps what was found out about statements, by their text. A workflow sends
// the same few again and again, and to read one costs more than to send it. What is kept
// is a pure function of what was asked. Only the text's SHA-256 is kept of it, since
// an expression can have written a value into it.
//
// It is two maps that take turns: what is asked for stays, and what nobody asked for
// while rememberedTexts others came goes.
type remembered struct {
	mu      sync.Mutex
	current map[remark]bool
	last    map[remark]bool
}

// question is all that an answer depends on.
type question struct {
	// about is ReadsOnly's, or Check's for a dialect and what is known of its server.
	about string
	known knownEscapes
	text  string
}

// remark is a question with the SHA-256 of its text.
type remark struct {
	about string
	known knownEscapes
	text  [sha256.Size]byte
}

type knownEscapes struct{ may, always bool }

const (
	rememberedTexts = 256
	// rememberedLength leaves out long texts, which mostly carry values of their own and
	// are never the same.
	rememberedLength = 4 << 10
)

var answers = remembered{current: map[remark]bool{}}

// of answers from memory, or asks find and remembers that.
func (answers *remembered) of(asked question, find func() bool) bool {
	if len(asked.text) > rememberedLength {
		return find()
	}
	key := remark{about: asked.about, known: asked.known, text: sha256.Sum256([]byte(asked.text))}
	answers.mu.Lock()
	answer, found := answers.current[key]
	if !found {
		if answer, found = answers.last[key]; found {
			answers.keep(key, answer)
		}
	}
	answers.mu.Unlock()
	if found {
		return answer
	}
	answer = find()
	answers.mu.Lock()
	defer answers.mu.Unlock()
	answers.keep(key, answer)
	return answer
}

// keep remembers an answer. The caller holds the lock.
func (answers *remembered) keep(key remark, answer bool) {
	if len(answers.current) >= rememberedTexts {
		answers.last, answers.current = answers.current, make(map[remark]bool, rememberedTexts)
	}
	answers.current[key] = answer
}
