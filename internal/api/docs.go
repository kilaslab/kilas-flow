package api

import (
	"net/http"

	"github.com/kilaslab/kilas-flow/internal/docspage"
)

// ScalarBundlePath is where the vendored Scalar bundle is served from.
const ScalarBundlePath = docspage.BundlePath

// docsHandler renders the self-hosted engine API reference.
func docsHandler(title string) http.Handler {
	return docspage.Handler(title+" Reference", OpenAPIPath+".json", OpenAPIPath+".yaml")
}
