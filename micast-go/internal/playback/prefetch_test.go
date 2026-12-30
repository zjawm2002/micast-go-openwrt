package playback

import (
	"io"
	"net/http"
	"sync/atomic"
	"testing"
)

type mediaTestTransport func(*http.Request) (*http.Response, error)

func (f mediaTestTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// Announcing a next track must not download it: the cache may live on tmpfs,
// and holding two tracks at once caused OOM kills on memory-constrained routers.
func TestPrefetchDoesNotDownloadOrHoldMedia(t *testing.T) {
	e := lifecycleEngine(t)
	var requests atomic.Int32
	e.transport = mediaTestTransport(func(*http.Request) (*http.Response, error) {
		requests.Add(1)
		return &http.Response{StatusCode: 200, Body: io.NopCloser(&emptyReader{})}, nil
	})
	s := e.newSession("dlna", Track{}, 0)
	e.PrefetchNext(s.identity, "http://media/next")
	if requests.Load() != 0 {
		t.Fatal("prefetch downloaded ahead", requests.Load())
	}
}

type emptyReader struct{}

func (*emptyReader) Read([]byte) (int, error) { return 0, io.EOF }
