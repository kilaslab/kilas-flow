package inbound

import (
	"testing"
	"time"
)

const PerConnection = perConnection

// LetNobodyIn has nobody accepted without room until the test is over.
func LetNobodyIn(t *testing.T) {
	before := oneMore
	oneMore = time.Hour
	t.Cleanup(func() { oneMore = before })
}
