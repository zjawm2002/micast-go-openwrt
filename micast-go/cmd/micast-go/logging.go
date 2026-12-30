package main

import (
	"io"
	"log/slog"
	"os"
	"path/filepath"
)

// setupLogFile tees the default slog output to a rotating log file in addition
// to stderr. OpenWrt keeps /var/log on tmpfs, so the log never wears flash and
// disappears on reboot; keeping stderr means `logread` still works as usual.
func setupLogFile(path string) error {
	const limit = 5 << 20
	if info, err := os.Stat(path); err == nil && info.Size() >= limit {
		_ = os.Rename(path, path+".1")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return err
	}
	file, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	slog.SetDefault(slog.New(slog.NewTextHandler(io.MultiWriter(os.Stderr, file), &slog.HandlerOptions{Level: slog.LevelInfo})))
	return nil
}
