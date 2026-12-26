package eventstream

import (
	"encoding/json"
	"errors"
	"fmt"
	"unicode/utf8"
)

// What travels between processes. A notification of PostgreSQL holds less than
// 8,000 bytes, so an event larger than that is cut, and its pieces follow each
// other in one transaction, which delivers them together and in order.

// pieceBytes is how much of an event one notice carries, counted as JSON writes
// it. The rest of a notice is well under a hundred bytes.
const pieceBytes = 7600

// statementBytes is about how much goes out in one statement.
const statementBytes = 1 << 20

type notice struct {
	Origin string `json:"o"`
	// ID counts the origin's events. With Part it also keeps two notices of a
	// transaction from being equal: PostgreSQL delivers those once.
	ID    uint64 `json:"i"`
	Part  int    `json:"p,omitempty"`
	Parts int    `json:"n"`
	Text  string `json:"t"`
}

type carried struct {
	Tenant  string `json:"tenant"`
	Channel string `json:"channel"`
	Name    string `json:"name,omitempty"`
	Data    string `json:"data"`
}

func (hub *Hub) send(tenantID string, events []Event) error {
	var payloads []string
	size := 0
	flush := func() error {
		if len(payloads) == 0 {
			return nil
		}
		if err := hub.relay(payloads); err != nil {
			return fmt.Errorf("the other servers could not be told about the event: %w", err)
		}
		payloads, size = nil, 0
		return nil
	}
	for _, event := range events {
		cut, err := hub.encode(tenantID, event)
		if err != nil {
			return err
		}
		payloads = append(payloads, cut...)
		size += len(event.Data)
		if size >= statementBytes {
			if err := flush(); err != nil {
				return err
			}
		}
	}
	return flush()
}

func (hub *Hub) encode(tenantID string, event Event) ([]string, error) {
	whole, err := json.Marshal(carried{Tenant: tenantID, Channel: event.Channel, Name: event.Name, Data: event.Data})
	if err != nil {
		return nil, err
	}
	pieces := cut(string(whole), pieceBytes)
	payloads := make([]string, len(pieces))
	id := hub.sent.Add(1)
	for index, piece := range pieces {
		payload, err := json.Marshal(notice{Origin: hub.origin, ID: id, Part: index, Parts: len(pieces), Text: piece})
		if err != nil {
			return nil, err
		}
		payloads[index] = string(payload)
	}
	return payloads, nil
}

// cut divides JSON text into pieces that take at most limit bytes once they are
// written as a JSON string again, never inside a character.
func cut(text string, limit int) []string {
	var pieces []string
	start, size := 0, 0
	for index, char := range text {
		cost := utf8.RuneLen(char)
		if char == '"' || char == '\\' {
			// All that is left to escape: the text is JSON already.
			cost = 2
		}
		if size+cost > limit {
			pieces = append(pieces, text[start:index])
			start, size = index, 0
		}
		size += cost
	}
	return append(pieces, text[start:])
}

// Receiver puts together what one connection to the database delivers.
type Receiver struct {
	hub    *Hub
	origin string
	id     uint64
	parts  int
	text   string
}

// Receiver reads the notices of one connection. A new connection needs a new
// one, because it may start in the middle of an event.
func (hub *Hub) Receiver() *Receiver { return &Receiver{hub: hub} }

// Receive takes one notice and delivers its event once it is whole.
func (receiver *Receiver) Receive(payload string) error {
	var piece notice
	if err := json.Unmarshal([]byte(payload), &piece); err != nil {
		return fmt.Errorf("read an event notice: %w", err)
	}
	if piece.Origin == receiver.hub.origin {
		return nil
	}
	if piece.Part == 0 {
		receiver.origin, receiver.id, receiver.parts, receiver.text = piece.Origin, piece.ID, 0, ""
	}
	if piece.Origin != receiver.origin || piece.ID != receiver.id || piece.Part != receiver.parts || piece.Parts <= piece.Part {
		receiver.text = ""
		return errors.New("an event arrived without its beginning")
	}
	receiver.parts++
	receiver.text += piece.Text
	if receiver.parts < piece.Parts {
		return nil
	}
	whole := receiver.text
	receiver.text = ""
	var event carried
	if err := json.Unmarshal([]byte(whole), &event); err != nil {
		return fmt.Errorf("read an event another server sent: %w", err)
	}
	if event.Tenant == "" {
		return errors.New("an event another server sent names no workspace")
	}
	receiver.hub.deliver(event.Tenant, Event{Channel: event.Channel, Name: event.Name, Data: event.Data})
	return nil
}
