package sqlguard

import "sync"

// remembered keeps what was found out about statements, by their text. A workflow sends
// the same few again and again, and to read one costs more than to send it. What is kept
// is a pure function of the key.
//
// It is two maps that take turns: what is asked for stays, and what nobody asked for
// while rememberedTexts others came goes.
type remembered struct {
	mu      sync.Mutex
	current map[question]bool
	last    map[question]bool
}

// question is all that an answer depends on.
type question struct {
	// about is ReadsOnly's, or Check's for a dialect and what is known of its server.
	about string
	known knownEscapes
	text  string
}

type knownEscapes struct{ may, always bool }

const (
	rememberedTexts = 256
	// rememberedLength leaves out long texts, which mostly carry values of their own.
	rememberedLength = 4 << 10
)

var answers = remembered{current: map[question]bool{}}

// of answers from memory, or asks find and remembers that.
func (answers *remembered) of(asked question, find func() bool) bool {
	if len(asked.text) > rememberedLength {
		return find()
	}
	answers.mu.Lock()
	answer, found := answers.current[asked]
	if !found {
		if answer, found = answers.last[asked]; found {
			answers.keep(asked, answer)
		}
	}
	answers.mu.Unlock()
	if found {
		return answer
	}
	answer = find()
	answers.mu.Lock()
	defer answers.mu.Unlock()
	answers.keep(asked, answer)
	return answer
}

// keep remembers an answer. The caller holds the lock.
func (answers *remembered) keep(asked question, answer bool) {
	if len(answers.current) >= rememberedTexts {
		answers.last, answers.current = answers.current, make(map[question]bool, rememberedTexts)
	}
	answers.current[asked] = answer
}
