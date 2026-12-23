package nodes

import (
	"github.com/kilaslab/kilas-flow/internal/ai"
	"github.com/kilaslab/kilas-flow/internal/ai/eino"
)

func init() { ai.RuntimeOverride = eino.New() }
