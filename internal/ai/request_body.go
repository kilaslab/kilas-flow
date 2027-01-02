package ai

import (
	"bytes"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
)

// A picture is in memory once, as the base64 text of its message. In the JSON of a
// request a mark stands for that text, and the request's body reads the text from where
// it is. So a conversation with pictures takes no more than they do, however often the
// model is called.

// pictureMark stands for one picture. Nobody outside this process can know it.
var pictureMark = rand.Text()

// smallPicture is one that may as well be in the JSON.
const smallPicture = 4 << 10

// withPictures is a payload whose JSON holds a mark for each of these, in this order.
type withPictures interface{ picturesApart() []string }

// pictureApart cuts a data URI in two: what its JSON holds, and the text that the mark at
// its end stands for, which is empty where the JSON holds all of it.
func pictureApart(image string) (uri, apart string) {
	head, data, found := strings.Cut(image, ",")
	if !found || len(data) < smallPicture || !strings.HasPrefix(head, "data:") || !strings.HasSuffix(head, ";base64") {
		return image, ""
	}
	for index := range len(data) {
		switch c := data[index]; {
		case 'a' <= c && c <= 'z', 'A' <= c && c <= 'Z', '0' <= c && c <= '9', c == '+', c == '/', c == '=', c == '-', c == '_':
		default:
			// JSON would write it in another way.
			return image, ""
		}
	}
	return head + "," + pictureMark, data
}

// setModelRequestBody gives a request its payload as JSON, which is let go of once it is
// sent. A model may take a minute to answer, and a request may hold large texts, so a
// request that is sent again is encoded again.
func setModelRequestBody(httpRequest *http.Request, payload any) error {
	body, length, err := modelRequestBody(payload)
	if err != nil {
		return err
	}
	httpRequest.Body, httpRequest.ContentLength = body, length
	httpRequest.GetBody = func() (io.ReadCloser, error) {
		body, _, err := modelRequestBody(payload)
		return body, err
	}
	return nil
}

func modelRequestBody(payload any) (body io.ReadCloser, length int64, err error) {
	encoded, err := json.Marshal(payload)
	if err != nil {
		return nil, 0, fmt.Errorf("encode model request: %w", err)
	}
	var pictures []string
	if held, can := payload.(withPictures); can {
		pictures = held.picturesApart()
	}
	parts := [][]byte{encoded}
	if len(pictures) > 0 {
		parts = bytes.Split(encoded, []byte(pictureMark))
	}
	if len(parts) != len(pictures)+1 {
		return nil, 0, errors.New("encode model request: a picture has no place in it")
	}
	// A reader that is at its end is let go of, with what it read.
	readers := make([]io.Reader, 0, 2*len(parts))
	for index, part := range parts {
		readers, length = append(readers, bytes.NewReader(part)), length+int64(len(part))
		if index < len(pictures) {
			readers, length = append(readers, strings.NewReader(pictures[index])), length+int64(len(pictures[index]))
		}
	}
	return io.NopCloser(io.MultiReader(readers...)), length, nil
}
