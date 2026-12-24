package engine

import (
	"strings"
	"sync"
	"time"
)

// seldom lets a message that would come many times a second through once a
// minute. One that says something else is let through at once: the numbers in it,
// such as the port of a connection, make no difference.
type seldom struct {
	mu   sync.Mutex
	last map[string]time.Time
}

func (messages *seldom) due(message string, now time.Time) bool {
	message = strings.Map(func(r rune) rune {
		if r >= '0' && r <= '9' {
			return -1
		}
		return r
	}, message)
	messages.mu.Lock()
	defer messages.mu.Unlock()
	if last, found := messages.last[message]; found && now.Sub(last) < time.Minute {
		return false
	}
	// What is older than a minute says nothing any more.
	for other, last := range messages.last {
		if now.Sub(last) >= time.Minute {
			delete(messages.last, other)
		}
	}
	if len(messages.last) >= 20 {
		return false
	}
	if messages.last == nil {
		messages.last = map[string]time.Time{}
	}
	messages.last[message] = now
	return true
}
