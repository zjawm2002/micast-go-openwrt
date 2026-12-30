package playback

import (
	"bytes"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func wavWithData(size int) []byte {
	header := wavHeader()
	binaryLE := func(offset int, value uint32) {
		header[offset] = byte(value)
		header[offset+1] = byte(value >> 8)
		header[offset+2] = byte(value >> 16)
		header[offset+3] = byte(value >> 24)
	}
	binaryLE(4, uint32(size+36))
	binaryLE(40, uint32(size))
	return append(header, make([]byte, size)...)
}

func TestNeedsSeekableFile(t *testing.T) {
	cases := []struct {
		name string
		head []byte
		raw  string
		want bool
	}{
		{"mp3", []byte("ID3\x04\x00\x00\x00\x00\x00\x00"), "http://lan/a.mp3", false},
		{"flac", []byte("fLaC\x00\x00\x00\x22"), "http://lan/a.flac", false},
		{"ogg", []byte("OggS\x00\x02\x00\x00"), "http://lan/a.ogg", false},
		{"mp4 magic", []byte("\x00\x00\x00\x20ftypM4A "), "http://lan/stream", true},
		{"mp4 extension", []byte("ID3\x04\x00\x00\x00\x00\x00\x00"), "http://lan/a.M4A?token=1", true},
		{"midat before ftyp", []byte("\x00\x00\x00\x08moov"), "http://lan/a", true},
	}
	for _, c := range cases {
		if got := needsSeekableFile(c.head, c.raw); got != c.want {
			t.Fatalf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
}

func TestWavDurationFromHeader(t *testing.T) {
	// 2 seconds of 44.1 kHz stereo 16-bit PCM = 352800 bytes.
	body := wavWithData(44100 * 4 * 2)
	if got := wavDuration(body[:512], int64(len(body))); got < 1.99 || got > 2.01 {
		t.Fatalf("duration = %v, want 2", got)
	}
	if got := wavDuration([]byte("not a wave"), 0); got != 0 {
		t.Fatalf("non-wav duration = %v", got)
	}
}

func TestOpenMediaStreamsCommonAudioWithoutSpooling(t *testing.T) {
	e := lifecycleEngine(t)
	body := wavWithData(44100 * 4 * 2)
	e.transport = mediaTestTransport(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, ContentLength: int64(len(body)), Body: io.NopCloser(bytes.NewReader(body))}, nil
	})
	s := e.newSession("dlna", Track{}, 0)
	media, err := e.openMedia(s, "http://media/song.wav")
	if err != nil {
		t.Fatal(err)
	}
	if media.stream == nil || media.path != "" {
		t.Fatal("wav should stream without a cache file", media)
	}
	if media.duration < 1.99 || media.duration > 2.01 {
		t.Fatalf("duration hint = %v", media.duration)
	}
	entries, _ := os.ReadDir(e.cacheDir)
	if len(entries) != 0 {
		t.Fatal("streaming left cache entries", entries)
	}
	media.Close()
}

func TestOpenMediaSpoolsMP4Only(t *testing.T) {
	e := lifecycleEngine(t)
	body := append([]byte("\x00\x00\x00\x20ftypM4A "), bytes.Repeat([]byte{1}, 1024)...)
	e.transport = mediaTestTransport(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, ContentLength: int64(len(body)), Body: io.NopCloser(bytes.NewReader(body))}, nil
	})
	s := e.newSession("dlna", Track{}, 0)
	media, err := e.openMedia(s, "http://media/song.m4a")
	if err != nil {
		t.Fatal(err)
	}
	defer media.Close()
	if media.path == "" || media.stream != nil {
		t.Fatal("mp4 must be spooled to a seekable file", media)
	}
	if filepath.Dir(media.path) != e.cacheDir || !strings.HasPrefix(filepath.Base(media.path), "media-") {
		t.Fatal("unexpected spool path", media.path)
	}
	data, err := os.ReadFile(media.path)
	if err != nil || !bytes.Equal(data, body) {
		t.Fatal("spooled content mismatch", err)
	}
}

func TestSpoolRejectsOversizedResponse(t *testing.T) {
	e := lifecycleEngine(t)
	body := append([]byte("\x00\x00\x00\x20ftypM4A "), bytes.Repeat([]byte{1}, 1024)...)
	e.transport = mediaTestTransport(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, ContentLength: maximumMediaBytes + 1, Body: io.NopCloser(bytes.NewReader(body))}, nil
	})
	s := e.newSession("dlna", Track{}, 0)
	if _, err := e.openMedia(s, "http://media/huge.m4a"); err == nil {
		t.Fatal("oversized media accepted")
	}
	entries, _ := os.ReadDir(e.cacheDir)
	if len(entries) != 0 {
		t.Fatal("failed request left cache entries", entries)
	}
}
