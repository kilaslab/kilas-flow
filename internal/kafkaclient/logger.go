package kafkaclient

import (
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/twmb/franz-go/pkg/kgo"
)

// quietFor is how long the library is not heard again on the same subject. It
// reports every attempt to reach a broker that is down.
const quietFor = time.Minute

// libraryLogger passes on what the library warns about, once a minute for each
// kind of message. Whatever it says is about something it goes on trying, so
// nothing here is an error: what ends a subscription is returned by Consume.
type libraryLogger struct {
	to *slog.Logger
	// password is taken out of whatever a broker answers a login with.
	password string

	mu    sync.Mutex
	heard map[string]*heard
}

type heard struct {
	at         time.Time
	suppressed int
}

func newLibraryLogger(to *slog.Logger, password string) kgo.Logger {
	if to == nil {
		to = slog.New(slog.DiscardHandler)
	}
	return &libraryLogger{to: to, password: password, heard: map[string]*heard{}}
}

func (*libraryLogger) Level() kgo.LogLevel { return kgo.LogLevelWarn }

// Log implements kgo.Logger. The library logs addresses, topics, groups and
// errors, never a login or a record; the values are clipped because some of them
// are the broker's own words.
func (logger *libraryLogger) Log(_ kgo.LogLevel, message string, pairs ...any) {
	now := time.Now()
	logger.mu.Lock()
	entry := logger.heard[message]
	if entry == nil {
		// The messages are constants of the library, so there are few.
		entry = &heard{}
		logger.heard[message] = entry
	} else if now.Sub(entry.at) < quietFor {
		entry.suppressed++
		logger.mu.Unlock()
		return
	}
	suppressed := entry.suppressed
	entry.at, entry.suppressed = now, 0
	logger.mu.Unlock()

	details := make([]string, 0, len(pairs)/2)
	for index := 0; index+1 < len(pairs); index += 2 {
		details = append(details, fmt.Sprintf("%v=%v", pairs[index], pairs[index+1]))
	}
	text := strings.Join(details, " ")
	if logger.password != "" {
		text = strings.ReplaceAll(text, logger.password, "[redacted]")
	}
	attributes := []any{"details", clip(text)}
	if suppressed > 0 {
		attributes = append(attributes, "repeated", suppressed)
	}
	logger.to.Warn("kafka: "+clip(message), attributes...)
}
