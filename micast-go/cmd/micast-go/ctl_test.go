package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"micastgo/internal/app"
	"micastgo/internal/server"
	"micastgo/internal/store"
	"micastgo/internal/testsupport"
)

type ctlTestEnv struct {
	dir     string
	runtime string
	server  *httptest.Server
}

func newCtlTestEnv(t *testing.T) *ctlTestEnv {
	t.Helper()
	dir := t.TempDir()
	config, err := store.NewConfig(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err = config.Update(func(c *store.Config) error {
		c.Owner = "test-user"
		c.Format = "mp3"
		c.Speakers["speaker"] = store.Speaker{ID: "speaker", Name: "客厅音箱", Hardware: "OH2", Joined: false, WholeHouse: false, Volume: 30, Format: "auto"}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	vault, err := store.NewVault(dir)
	if err != nil {
		t.Fatal(err)
	}
	cloud := &testsupport.Cloud{}
	application, err := app.New(config, vault, cloud)
	if err != nil {
		t.Fatal(err)
	}
	key := bytes.Repeat([]byte{7}, 32)
	if err = os.WriteFile(filepath.Join(dir, "access.key"), key, 0600); err != nil {
		t.Fatal(err)
	}
	access, err := server.NewAccessControl(dir, key)
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(server.New(application, key, server.Options{Access: access, DataDir: dir}))
	t.Cleanup(ts.Close)
	runtime := filepath.Join(t.TempDir(), "runtime.json")
	addr := strings.TrimPrefix(ts.URL, "http://")
	data, _ := json.Marshal(ctlRuntime{Addr: addr, DataDir: dir})
	if err = os.WriteFile(runtime, data, 0600); err != nil {
		t.Fatal(err)
	}
	return &ctlTestEnv{dir: dir, runtime: runtime, server: ts}
}

func (e *ctlTestEnv) run(t *testing.T, args ...string) (int, map[string]any, string) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	full := append([]string{"--runtime", e.runtime}, args...)
	code := runCtlIO(full, &stdout, &stderr)
	raw := strings.TrimSpace(stdout.String())
	var parsed map[string]any
	if err := json.Unmarshal([]byte(raw), &parsed); err != nil {
		t.Fatalf("ctl %v returned non-JSON output %q: %v", args, raw, err)
	}
	return code, parsed, raw
}

func TestCtlStatusAndSettings(t *testing.T) {
	env := newCtlTestEnv(t)

	code, status, raw := env.run(t, "status")
	if code != 0 {
		t.Fatalf("status failed: %s", raw)
	}
	if status["version"] != "0.1.2" {
		t.Fatalf("unexpected version: %v", status["version"])
	}
	if strings.Contains(raw, "070707") {
		t.Fatal("access key leaked into ctl output")
	}

	code, out, raw := env.run(t, "settings", "--name", "我的音箱", "--format", "flac", "--volume-mode", "linked")
	if code != 0 || out["ok"] != true {
		t.Fatalf("settings failed: %s", raw)
	}
	_, status, _ = env.run(t, "status")
	config := status["config"].(map[string]any)
	if config["name"] != "我的音箱" || config["format"] != "flac" || config["volume_mode"] != "linked" {
		t.Fatalf("settings not persisted: %v", config)
	}
	if config["mode"] != "whole_house" || config["selected"] != "" {
		t.Fatalf("unspecified settings were not preserved: %v", config)
	}

	code, out, _ = env.run(t, "settings", "--format", "ogg")
	if code == 0 || out["error"] == nil {
		t.Fatalf("invalid format should fail: %v", out)
	}
}

func TestCtlDeviceUpdate(t *testing.T) {
	env := newCtlTestEnv(t)

	code, out, raw := env.run(t, "device-update", "--id", "speaker", "--joined", "1", "--whole-house", "1", "--volume", "42", "--delay", "120", "--format", "wav", "--muted", "1")
	if code != 0 || out["ok"] != true {
		t.Fatalf("device-update failed: %s", raw)
	}
	_, status, _ := env.run(t, "status")
	devices := status["devices"].([]any)
	if len(devices) != 1 {
		t.Fatalf("expected one device, got %v", devices)
	}
	device := devices[0].(map[string]any)
	if device["joined"] != true || device["whole_house"] != true || device["volume"] != float64(42) ||
		device["delay_ms"] != float64(120) || device["format"] != "wav" || device["muted"] != true {
		t.Fatalf("device fields not updated: %v", device)
	}

	code, out, _ = env.run(t, "device-update", "--id", "speaker")
	if code == 0 || out["error"] == nil {
		t.Fatalf("empty device update should fail: %v", out)
	}
	code, out, _ = env.run(t, "device-update", "--id", "missing", "--joined", "1")
	if code == 0 || out["error"] == nil {
		t.Fatalf("unknown device should fail: %v", out)
	}
	code, out, _ = env.run(t, "device-update", "--id", "speaker", "--volume", "101")
	if code == 0 || out["error"] == nil {
		t.Fatalf("out-of-range volume should fail: %v", out)
	}
}

func TestCtlControlValidation(t *testing.T) {
	env := newCtlTestEnv(t)

	code, out, _ := env.run(t, "control", "--action", "volume", "--volume", "150")
	if code == 0 || out["error"] == nil {
		t.Fatalf("out-of-range volume should fail: %v", out)
	}
	code, out, _ = env.run(t, "control", "--action", "dance")
	if code == 0 || out["error"] == nil {
		t.Fatalf("unknown action should fail: %v", out)
	}
	code, out, _ = env.run(t, "control", "--action", "play_url", "--url", "file:///etc/passwd")
	if code == 0 || out["error"] == nil {
		t.Fatalf("non-http url should fail: %v", out)
	}
}

func TestCtlPasswordLifecycle(t *testing.T) {
	env := newCtlTestEnv(t)

	code, out, raw := env.run(t, "password", "--enabled", "1", "--password", "secret123")
	if code != 0 || out["required"] != true {
		t.Fatalf("enable password failed: %s", raw)
	}
	_, info, _ := env.run(t, "access")
	if info["required"] != true || info["authenticated"] != true {
		t.Fatalf("bearer key must stay authenticated after enabling password: %v", info)
	}
	code, out, _ = env.run(t, "password", "--enabled", "0")
	if code == 0 || out["error"] == nil {
		t.Fatalf("disabling without current password should fail: %v", out)
	}
	code, out, _ = env.run(t, "password", "--enabled", "0", "--current", "secret123")
	if code != 0 || out["required"] != false {
		t.Fatalf("disable password with current password failed: %v", out)
	}
}

func TestCtlReportsServerErrors(t *testing.T) {
	env := newCtlTestEnv(t)

	code, out, _ := env.run(t, "qr-start")
	if code == 0 || out["error"] == nil {
		t.Fatalf("fake cloud QR should surface server error: %v", out)
	}
	code, out, _ = env.run(t, "nonexistent")
	if code == 0 || out["error"] == nil {
		t.Fatalf("unknown command should fail: %v", out)
	}
}

func TestCtlUnreachableService(t *testing.T) {
	env := newCtlTestEnv(t)
	env.server.Close()

	code, out, _ := env.run(t, "status")
	if code == 0 || out["error"] == nil {
		t.Fatalf("unreachable service should fail with JSON error: %v", out)
	}
}

func TestResolveCtlTargetFallsBackToDefaults(t *testing.T) {
	addr, dir := resolveCtlTarget(filepath.Join(t.TempDir(), "missing.json"), "", "")
	if addr != "127.0.0.1:42310" || dir != "/etc/micast-go" {
		t.Fatalf("unexpected defaults: %q %q", addr, dir)
	}
	addr, dir = resolveCtlTarget(filepath.Join(t.TempDir(), "missing.json"), "0.0.0.0:5000", "/data")
	if addr != "127.0.0.1:5000" || dir != "/data" {
		t.Fatalf("unexpected wildcard mapping: %q %q", addr, dir)
	}
}

var _ = http.MethodGet
