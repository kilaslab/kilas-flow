package nodes

import (
	"context"
	"strings"
	"time"
)

// SetYouTubeAPIRootsForTest aims the YouTube node at a stub and sets how much
// of a video one upload request carries, and returns the function that puts
// the real values back. A chunk of 0 keeps the current size.
func SetYouTubeAPIRootsForTest(api, upload string, chunk int) func() {
	previousAPI, previousUpload, previousChunk := youTubeAPIRoot, youTubeUploadAPIRoot, youTubeUploadChunk
	if api != "" {
		youTubeAPIRoot = strings.TrimRight(api, "/")
	}
	if upload != "" {
		youTubeUploadAPIRoot = strings.TrimRight(upload, "/")
	}
	if chunk > 0 {
		youTubeUploadChunk = chunk
	}
	return func() {
		youTubeAPIRoot, youTubeUploadAPIRoot, youTubeUploadChunk = previousAPI, previousUpload, previousChunk
	}
}

// SetYouTubeSleepForTest replaces the wait before an upload retry with record,
// which is told each wait and returns at once, and returns the function that
// puts the real wait back.
func SetYouTubeSleepForTest(record func(time.Duration)) func() {
	previous := youTubeSleep
	youTubeSleep = func(_ context.Context, wait time.Duration) error {
		record(wait)
		return nil
	}
	return func() { youTubeSleep = previous }
}
