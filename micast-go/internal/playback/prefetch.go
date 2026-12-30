package playback

// PrefetchNext is kept for protocol adapters that announce a next track, but it
// no longer downloads ahead. The previous implementation spooled the next item
// into the media cache, which lives on tmpfs on OpenWrt; holding two tracks at
// once doubled peak memory use and caused OOM kills on small routers. The next
// track is streamed when it actually starts.
func (e *Engine) PrefetchNext(owner, raw string) {}
