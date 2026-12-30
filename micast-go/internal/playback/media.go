package playback

import (
	"bufio"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"micastgo/internal/version"
	"net"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"
)

// maximumMediaBytes bounds both streamed and spooled input.
const maximumMediaBytes = 200 * 1024 * 1024

// Media downloads are allowed from the LAN, but never from loopback or
// link-local service addresses. Resolve and validate again when dialing.
func mediaTransport() *http.Transport {
	return &http.Transport{Proxy: nil, DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(address)
		if err != nil {
			return nil, err
		}
		ips, err := net.DefaultResolver.LookupIPAddr(ctx, host)
		if err != nil {
			return nil, err
		}
		for _, ip := range ips {
			if ip.IP.IsLoopback() || ip.IP.IsLinkLocalUnicast() || ip.IP.IsLinkLocalMulticast() || !ip.IP.IsGlobalUnicast() {
				continue
			}
			conn, err := (&net.Dialer{Timeout: 5 * time.Second}).DialContext(ctx, network, net.JoinHostPort(ip.IP.String(), port))
			if err == nil {
				return conn, nil
			}
		}
		return nil, errors.New("媒体地址不可访问")
	}, TLSHandshakeTimeout: 5 * time.Second, ResponseHeaderTimeout: 10 * time.Second, IdleConnTimeout: 30 * time.Second}
}
func validMediaURL(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && u.Hostname() != "" && u.User == nil && (u.Scheme == "http" || u.Scheme == "https")
}
func (e *Engine) PlayMedia(raw string, track Track, position float64, continuation ...bool) (string, error) {
	receipt, err := e.StartFile(StartRequest{Protocol: "dlna", URI: raw, Track: track, Position: position, Continuation: len(continuation) > 0 && continuation[0]})
	return receipt.Identity, err
}

// AdvanceMedia validates completion and replaces the generation in one
// transaction. A delayed completion must never replace a newer AirPlay cast.
func (e *Engine) AdvanceMedia(owner, raw string, track Track) (string, error) {
	receipt, err := e.AdvanceFile(StartRequest{Owner: owner, URI: raw, Track: track, Continuation: true})
	return receipt.Identity, err
}

// AdvanceFile is AdvanceMedia with an explicit command order.
func (e *Engine) AdvanceFile(req StartRequest) (Receipt, error) {
	e.op.Lock()
	defer e.op.Unlock()
	e.mu.RLock()
	s := e.current
	e.mu.RUnlock()
	if s == nil || req.Owner == "" || s.identity != req.Owner || s.mode != fileSource {
		return Receipt{}, errors.New("播放会话已被新的投放替代")
	}
	s.mu.Lock()
	finished := s.finished && s.state == "stopped"
	s.mu.Unlock()
	if !finished {
		return Receipt{}, errors.New("当前媒体尚未播放结束")
	}
	return e.startLocked(startSpec{mode: fileSource, protocol: "dlna", trackID: req.TrackID, owner: req.Owner, uri: req.URI, track: req.Track, position: 0, continuation: true, seq: req.Seq})
}

// mediaSource is either a live HTTP stream or a seekable temporary file.
// Streaming avoids holding a whole track in memory-backed storage (tmpfs on
// OpenWrt) while it plays.
type mediaSource struct {
	path     string
	stream   io.ReadCloser
	duration float64 // optional duration hint derived from the response headers
}

func (m *mediaSource) Close() {
	if m.stream != nil {
		m.stream.Close()
		m.stream = nil
	}
}

type mediaStream struct {
	r         *bufio.Reader
	body      io.ReadCloser
	transport *http.Transport
	n         int64
}

func (m *mediaStream) Read(p []byte) (int, error) {
	n, err := m.r.Read(p)
	m.n += int64(n)
	if m.n > maximumMediaBytes {
		return n, errors.New("媒体超过 200 MiB")
	}
	return n, err
}

func (m *mediaStream) Close() error {
	if m.transport != nil {
		m.transport.CloseIdleConnections()
	}
	return m.body.Close()
}

// needsSeekableFile reports whether the container cannot be decoded reliably
// from a non-seekable pipe. MP4/M4A files often keep their moov atom at the end,
// so they still need a temporary file; other audio formats are streamed.
func needsSeekableFile(head []byte, raw string) bool {
	if len(head) >= 8 {
		switch string(head[4:8]) {
		case "ftyp", "moov", "mdat", "free", "wide", "skip":
			return true
		}
	}
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	switch strings.ToLower(path.Ext(u.Path)) {
	case ".mp4", ".m4a", ".m4v", ".m4b", ".mov", ".3gp", ".3g2", ".mj2":
		return true
	}
	return false
}

// openMedia starts fetching the media. Streamable formats are returned as an
// open HTTP body and decoded through FFmpeg's stdin without touching disk.
// Seekable containers are spooled to the cache directory (only one at a time).
func (e *Engine) openMedia(s *session, raw string) (mediaSource, error) {
	e.cacheMu.Lock()
	if e.cacheURL == raw && e.cachePath != "" {
		p := e.cachePath
		e.cacheMu.Unlock()
		return mediaSource{path: p}, nil
	}
	e.cacheMu.Unlock()

	var transport *http.Transport
	var round http.RoundTripper
	if e.transport != nil {
		round = e.transport
	} else {
		transport = mediaTransport()
		round = transport
	}
	closeTransport := func() {
		if transport != nil {
			transport.CloseIdleConnections()
		}
	}
	client := &http.Client{Transport: round, CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) > 6 || !validMediaURL(req.URL.String()) {
			return errors.New("无效媒体重定向")
		}
		return nil
	}}
	req, err := http.NewRequestWithContext(s.ctx, "GET", raw, nil)
	if err != nil {
		closeTransport()
		return mediaSource{}, err
	}
	req.Header.Set("User-Agent", "MiCast-Go/"+version.Version)
	resp, err := client.Do(req)
	if err != nil {
		closeTransport()
		return mediaSource{}, err
	}
	fail := func(err error) (mediaSource, error) {
		resp.Body.Close()
		closeTransport()
		return mediaSource{}, err
	}
	if resp.StatusCode != 200 || resp.ContentLength > maximumMediaBytes {
		return fail(errors.New("媒体响应失败或超过 200 MiB"))
	}
	body := bufio.NewReaderSize(resp.Body, 32*1024)
	head, _ := body.Peek(512)
	if needsSeekableFile(head, raw) {
		p, err := e.spoolMedia(s, raw, resp, body)
		closeTransport()
		if err != nil {
			resp.Body.Close()
			return mediaSource{}, err
		}
		return mediaSource{path: p}, nil
	}
	// WAV headers carry the data size, but FFmpeg reports "Duration: N/A" for
	// non-seekable WAV pipes. Derive the duration from the header instead.
	duration := wavDuration(head, resp.ContentLength)
	return mediaSource{stream: &mediaStream{r: body, body: resp.Body, transport: transport}, duration: duration}, nil
}

// wavDuration reads the fmt and data chunks of a canonical RIFF/WAVE header.
// It returns 0 when the header is incomplete or not PCM WAV.
func wavDuration(head []byte, contentLength int64) float64 {
	if len(head) < 12 || string(head[0:4]) != "RIFF" || string(head[8:12]) != "WAVE" {
		return 0
	}
	var sampleRate, blockAlign, dataSize int64
	pos := 12
	for pos+8 <= len(head) {
		id := string(head[pos : pos+4])
		size := int64(binary.LittleEndian.Uint32(head[pos+4 : pos+8]))
		body := pos + 8
		switch id {
		case "fmt ":
			if body+16 <= len(head) {
				sampleRate = int64(binary.LittleEndian.Uint32(head[body+4 : body+8]))
				blockAlign = int64(binary.LittleEndian.Uint16(head[body+12 : body+14]))
			}
		case "data":
			if body <= len(head) {
				dataSize = size
				if dataSize == 0 || dataSize == 0xFFFFFFFF {
					if contentLength > int64(body) {
						dataSize = contentLength - int64(body)
					}
				}
			}
		}
		if id == "data" || size < 0 {
			break
		}
		next := int64(body) + size + size%2
		if next > int64(len(head)) {
			break
		}
		pos = int(next)
	}
	if sampleRate <= 0 || blockAlign <= 0 || dataSize <= 0 {
		return 0
	}
	return float64(dataSize) / (float64(sampleRate) * float64(blockAlign))
}

// spoolMedia writes a seekable container into this engine's cache directory and
// keeps it until the next track replaces it or the engine closes.
func (e *Engine) spoolMedia(s *session, raw string, resp *http.Response, body io.Reader) (string, error) {
	f, err := os.CreateTemp(e.cacheDir, "media-*")
	if err != nil {
		return "", err
	}
	p := f.Name()
	keep := false
	defer func() {
		f.Close()
		if !keep {
			os.Remove(p)
		}
	}()
	// A stalled origin must not pin a download forever.
	watchdog := time.AfterFunc(120*time.Second, func() { resp.Body.Close() })
	defer watchdog.Stop()
	n, err := io.Copy(f, io.LimitReader(body, maximumMediaBytes+1))
	if err != nil || n == 0 || n > maximumMediaBytes {
		return "", errors.New("媒体下载未完成或超过 200 MiB")
	}
	if err = f.Close(); err != nil {
		return "", err
	}
	e.op.Lock()
	defer e.op.Unlock()
	if !e.isCurrent(s) || s.ctx.Err() != nil {
		return "", context.Canceled
	}
	e.cacheMu.Lock()
	old := e.cachePath
	e.cachePath, e.cacheURL = p, raw
	e.cacheMu.Unlock()
	if old != "" && old != p {
		os.Remove(old)
	}
	keep = true
	return p, nil
}

// removeStaleMedia discards spool files left by a previous process that was
// killed before it could clean up. Only this engine's own temp files match.
func removeStaleMedia(dir string) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, entry := range entries {
		if !entry.IsDir() && strings.HasPrefix(entry.Name(), "media-") {
			os.Remove(filepath.Join(dir, entry.Name()))
		}
	}
}
