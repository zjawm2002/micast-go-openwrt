package playback

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

// ErrSuperseded means a newer cast was accepted before this command ran.
var ErrSuperseded = errors.New("投送已被更新的命令替代")

// StartRequest is the protocol-neutral way to begin a cast. Seq comes from
// Engine.Sequence and orders starts across every protocol sharing this entry.
type StartRequest struct {
	Seq          uint64
	Protocol     string
	TrackID      string
	Owner        string
	URI          string
	Track        Track
	Position     float64
	Continuation bool
	AwaitMedia   bool
}

// Receipt identifies the logical cast and its first pipeline.
type Receipt struct {
	Identity   string
	PipelineID string
	TrackID    string
}

// Sequence allocates a process-wide command order for one receiver entry.
func (e *Engine) Sequence() uint64 { return e.sequence.Add(1) }

// acceptStart lets only a start at least as new as the last accepted one run.
// A stale queued start from another protocol can never take the speakers back.
func (e *Engine) acceptStart(seq uint64) bool {
	if seq == 0 {
		return true
	}
	for {
		last := e.lastStart.Load()
		if seq < last {
			return false
		}
		if e.lastStart.CompareAndSwap(last, seq) {
			return true
		}
	}
}

type startSpec struct {
	mode          sourceMode
	protocol      string
	trackID       string
	owner         string
	uri           string
	track         Track
	position      float64
	continuation  bool
	input         io.ReadCloser
	awaitMedia    bool
	initialVolume []int
	seq           uint64
}

func (e *Engine) StartFile(req StartRequest) (Receipt, error) {
	e.op.Lock()
	defer e.op.Unlock()
	if req.Protocol == "" {
		req.Protocol = "dlna"
	}
	return e.startLocked(startSpec{mode: fileSource, protocol: req.Protocol, trackID: req.TrackID, owner: req.Owner, uri: req.URI, track: req.Track, position: req.Position, continuation: req.Continuation, seq: req.Seq})
}

func (e *Engine) StartStream(req StartRequest, input io.ReadCloser, initialVolume ...int) (Receipt, error) {
	e.op.Lock()
	defer e.op.Unlock()
	if req.Protocol == "" {
		req.Protocol = "airplay"
	}
	receipt, err := e.startLocked(startSpec{mode: streamSource, protocol: req.Protocol, trackID: req.TrackID, owner: req.Owner, track: req.Track, input: input, awaitMedia: req.AwaitMedia, initialVolume: initialVolume, seq: req.Seq})
	if err != nil {
		input.Close()
	}
	return receipt, err
}

// Preempt stops the current pipeline without waiting on the cloud. Callers use
// it when a controller replaces media; the following Play establishes the new
// source, so a slow stop must never delay the protocol response.
func (e *Engine) Preempt(owner string) {
	if owner == "" {
		return
	}
	e.mu.RLock()
	s := e.current
	e.mu.RUnlock()
	if s == nil || s.identity != owner {
		return
	}
	s.mu.Lock()
	if s.state == "stopped" {
		s.mu.Unlock()
		return
	}
	s.state, s.endReason, s.finished = "stopped", "preempted", false
	s.signalLocked()
	s.mu.Unlock()
	e.cancel(s)
	e.stopRouteSource(s)
	e.notifyChange()
}

// stopRouteSource tells the cloud to stop this pipeline without taking the
// operation lock, so a new cast never waits behind a slow stop.
func (e *Engine) stopRouteSource(s *session) {
	if e.app == nil || e.closing.Load() {
		return
	}
	e.wg.Add(1)
	go func() {
		defer e.wg.Done()
		ctx, cancel := context.WithTimeout(e.ctx, 3*time.Second)
		defer cancel()
		_, _ = e.app.ControlRouteSource(ctx, e.route, "stream:"+s.id, "stop", 0)
	}()
}

// Caller holds op.
func (e *Engine) startLocked(spec startSpec) (Receipt, error) {
	if spec.mode == fileSource {
		if !validMediaURL(spec.uri) || spec.position < 0 || spec.position > 86400 {
			return Receipt{}, errors.New("无效媒体地址或播放位置")
		}
	}
	if e.closed || e.closing.Load() {
		return Receipt{}, errors.New("投送入口已关闭")
	}
	if spec.owner != "" {
		e.mu.RLock()
		current := e.current
		e.mu.RUnlock()
		if current == nil || current.identity != spec.owner {
			return Receipt{}, errors.New("播放会话已被新的投放替代")
		}
	}
	if spec.seq != 0 && !e.acceptStart(spec.seq) {
		return Receipt{}, ErrSuperseded
	}
	s := e.newSessionFor(spec.mode, spec.protocol, spec.trackID, spec.track, spec.position, spec.owner)
	s.mu.Lock()
	s.mediaURL = spec.uri
	s.continuation = spec.continuation
	if spec.mode == streamSource {
		s.source = spec.input
		s.awaitMedia = spec.awaitMedia
	}
	s.mu.Unlock()
	if len(spec.initialVolume) > 0 {
		e.volumeMu.Lock()
		e.requestedVolume = new(int)
		*e.requestedVolume = max(0, min(100, spec.initialVolume[0]))
		e.requestedMuted = false
		v := *e.requestedVolume
		e.volumeMu.Unlock()
		s.mu.Lock()
		s.targetGain = volumeGain(v)
		s.hardwareVolume = &v
		s.mu.Unlock()
	}
	if spec.mode == streamSource {
		e.prepare(s)
		e.wg.Add(1)
		go func() {
			defer e.wg.Done()
			e.consume(s, spec.input)
		}()
	} else {
		e.wg.Add(1)
		go func() {
			defer e.wg.Done()
			e.decodeFile(s)
		}()
	}
	return Receipt{Identity: s.identity, PipelineID: s.id, TrackID: s.trackID}, nil
}

func (e *Engine) decodeFile(s *session) {
	s.mu.Lock()
	raw, position, needDuration := s.mediaURL, s.position, s.track.Duration <= 0
	s.mu.Unlock()
	media, err := e.openMedia(s, raw)
	if err != nil {
		if s.ctx.Err() == nil {
			e.fail(s, "媒体下载失败，请检查来源地址和文件大小")
		}
		return
	}
	defer media.Close()
	if s.ctx.Err() != nil {
		return
	}
	s.record("media_ready", "", 0)
	if needDuration && media.duration > 0 {
		e.setProbedDuration(s, media.duration)
		needDuration = false
	}
	reader, writer := io.Pipe()
	s.mu.Lock()
	s.source = reader
	s.mu.Unlock()
	defer reader.Close()
	level := "error"
	if needDuration {
		// FFmpeg prints the container duration to stderr while opening input.
		level = "info"
	}
	args := []string{"-hide_banner", "-loglevel", level, "-nostdin", "-threads", "1"}
	if media.path != "" {
		args = append(args, "-protocol_whitelist", "file,pipe")
	} else {
		args = append(args, "-protocol_whitelist", "pipe")
	}
	args = append(args, "-format_whitelist", "mp3,aac,flac,wav,mov,mp4,m4a,3gp,3g2,mj2,ogg")
	if media.path != "" {
		if position > 0 {
			args = append(args, "-ss", strconv.FormatFloat(position, 'f', 3, 64))
		}
		args = append(args, "-i", media.path)
	} else {
		args = append(args, "-i", "pipe:0")
		if position > 0 {
			// Pipes cannot seek: decode and discard audio up to the target.
			args = append(args, "-ss", strconv.FormatFloat(position, 'f', 3, 64))
		}
	}
	args = append(args, "-map", "0:a:0", "-vn", "-sn", "-dn", "-ar", "44100", "-ac", "2", "-c:a", "pcm_s16le", "-f", "s16le", "pipe:1")
	command := exec.CommandContext(s.ctx, e.binary, args...)
	if media.stream != nil {
		command.Stdin = media.stream
	}
	command.Stdout = writer
	command.WaitDelay = 2 * time.Second
	logs, err := command.StderrPipe()
	if err != nil {
		writer.CloseWithError(err)
		e.fail(s, "无法启动媒体解码")
		return
	}
	if err = command.Start(); err != nil {
		writer.CloseWithError(err)
		e.fail(s, "无法启动媒体解码")
		return
	}
	e.prepare(s)
	done := make(chan struct{})
	go func() { defer close(done); e.consume(s, reader) }()
	logsDone := make(chan struct{})
	go func() {
		defer close(logsDone)
		e.watchDecoderLog(s, logs, needDuration)
	}()
	err = command.Wait()
	if err != nil && s.ctx.Err() == nil {
		e.fail(s, "媒体解码失败或格式不支持")
	}
	writer.Close()
	<-done
	<-logsDone
}

// watchDecoderLog drains decoder diagnostics and, while parsing is enabled,
// reads the input duration from FFmpeg's opening report. Continuously draining
// keeps a chatty child process from blocking on a full stderr pipe.
func (e *Engine) watchDecoderLog(s *session, r io.Reader, parse bool) {
	buf := make([]byte, 4096)
	var line []byte
	for {
		n, err := r.Read(buf)
		if n > 0 && parse {
			line = append(line, buf[:n]...)
			for {
				i := bytes.IndexByte(line, '\n')
				if i < 0 {
					break
				}
				text := string(line[:i])
				line = line[i+1:]
				if d := parseFFmpegDuration(text); d > 0 {
					parse = false
					line = nil
					e.setProbedDuration(s, d)
					break
				}
			}
			// Metadata lines can be very long; only keep a bounded tail.
			if len(line) > 4096 {
				line = line[len(line)-4096:]
			}
		}
		if err != nil {
			return
		}
	}
}

func (e *Engine) setProbedDuration(s *session, duration float64) {
	if duration <= 0 || !e.isCurrent(s) || s.ctx.Err() != nil {
		return
	}
	s.mu.Lock()
	if s.track.Duration > 0 || s.state == "stopped" || s.state == "error" {
		s.mu.Unlock()
		return
	}
	s.track.Duration = duration
	s.mu.Unlock()
	s.record("duration_probed", "", 0)
}

func parseFFmpegDuration(output string) float64 {
	for _, line := range strings.Split(output, "\n") {
		_, rest, ok := strings.Cut(line, "Duration:")
		if !ok {
			continue
		}
		value := strings.TrimSpace(strings.SplitN(rest, ",", 2)[0])
		if value == "" || strings.HasPrefix(value, "N/A") {
			return 0
		}
		parts := strings.Split(value, ":")
		if len(parts) != 3 {
			return 0
		}
		hours, err1 := strconv.Atoi(parts[0])
		minutes, err2 := strconv.Atoi(parts[1])
		seconds, err3 := strconv.ParseFloat(parts[2], 64)
		if err1 != nil || err2 != nil || err3 != nil || hours < 0 || minutes < 0 || minutes > 59 || seconds < 0 || seconds >= 60 {
			return 0
		}
		return float64(hours*3600+minutes*60) + seconds
	}
	return 0
}
