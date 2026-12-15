package nodes

import (
	"strings"

	"github.com/kilaslab/kilas-flow/internal/safehttp"
)

// NewOpenWeatherMapExecutorAt aims the OpenWeatherMap node at a stand-in for
// the API, leaving everything else as composition builds it.
func NewOpenWeatherMapExecutorAt(policy safehttp.Policy, root string) *OpenWeatherMapExecutor {
	executor := NewOpenWeatherMapExecutor(policy)
	executor.root = strings.TrimRight(root, "/")
	return executor
}
