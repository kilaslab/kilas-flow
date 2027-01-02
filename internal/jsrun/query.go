package jsrun

import (
	"fmt"

	"github.com/kilaslab/kilas-flow/internal/expression"
)

// MaxQueryBytes bounds what one $jmespath call is handed and answers with, as
// JSON: as much as a node's whole input may be.
const MaxQueryBytes = 32 << 20

// Query answers $jmespath: data and the answer are JSON. It is the expression
// engine's own, within what an expression may use, so that code and a `{{ }}`
// field get the same answer. done ends it early.
//
// goja asks it where the code runs, and a Node.js worker asks the server.
func Query(data, query string, done <-chan struct{}) (string, error) {
	if len(data) > MaxQueryBytes {
		return "", fmt.Errorf("$jmespath(): the data is more than %s as JSON; query a part of it", byteSize(MaxQueryBytes))
	}
	answer, err := expression.JMESPathJSON(data, query, done)
	if err != nil {
		return "", err
	}
	if len(answer) > MaxQueryBytes {
		return "", fmt.Errorf("$jmespath(): the answer is more than %s as JSON; ask for a part of it", byteSize(MaxQueryBytes))
	}
	return answer, nil
}
