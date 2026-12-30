package main

// ctl.go implements the OpenWrt management bridge ("micast-go ctl ...").
//
// The LuCI application and the command line helper never talk to the cloud or
// edit the on-disk configuration directly. Instead they call the local
// management API over HTTP with the per-installation access key
// (<data-dir>/access.key) as a Bearer token. That key is only readable by root,
// the same privilege level that LuCI already requires to manage services.
//
// All subcommands print exactly one JSON document on stdout so the rpcd ucode
// bridge can forward the result to the browser without additional parsing.

import (
	"bytes"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const defaultCtlRuntime = "/var/run/micast-go/runtime.json"

type ctlRuntime struct {
	Addr    string `json:"addr"`
	DataDir string `json:"data_dir"`
}

type ctlClient struct {
	base string
	key  string
	http *http.Client
}

type ctlError struct {
	Error string `json:"error"`
}

func runCtl(args []string) int {
	return runCtlIO(args, os.Stdout, os.Stderr)
}

func runCtlIO(args []string, stdout, stderr io.Writer) int {
	global := flag.NewFlagSet("ctl", flag.ContinueOnError)
	global.SetOutput(stderr)
	runtimePath := global.String("runtime", defaultCtlRuntime, "init 脚本写入的运行时信息文件")
	addr := global.String("addr", "", "管理 API 地址（默认读取 runtime.json）")
	dataDir := global.String("data-dir", "", "数据目录（默认读取 runtime.json）")
	if err := global.Parse(args); err != nil {
		return ctlFail(stdout, err)
	}
	if global.NArg() == 0 {
		return ctlFail(stdout, errors.New("用法: micast-go ctl [--addr host:port] [--data-dir dir] <命令> [参数]"))
	}
	command := global.Arg(0)
	rest := global.Args()[1:]

	targetAddr, targetDir := resolveCtlTarget(*runtimePath, *addr, *dataDir)
	if command == "help" {
		ctlUsage(stderr)
		return 0
	}
	client, err := newCtlClient(targetAddr, targetDir)
	if err != nil {
		return ctlFail(stdout, err)
	}
	out, err := client.dispatch(command, rest)
	if err != nil {
		return ctlFail(stdout, err)
	}
	if len(bytes.TrimSpace(out)) == 0 {
		out = []byte(`{"ok":true}`)
	}
	stdout.Write(bytes.TrimSpace(out))
	fmt.Fprintln(stdout)
	return 0
}

func ctlFail(stdout io.Writer, err error) int {
	data, _ := json.Marshal(ctlError{Error: err.Error()})
	stdout.Write(data)
	fmt.Fprintln(stdout)
	return 1
}

func ctlUsage(w io.Writer) {
	fmt.Fprintln(w, `micast-go ctl — OpenWrt 本地管理桥接

全局参数（写在命令前）:
  --runtime FILE    运行时信息文件，默认 /var/run/micast-go/runtime.json
  --addr HOST:PORT  管理 API 地址，默认取 runtime.json 或 127.0.0.1:42310
  --data-dir DIR    数据目录，默认取 runtime.json 或 /etc/micast-go

命令:
  ping | status | access | routes | playback [--route ROUTE] | diagnostics
  qr-start | qr-image --id ID | qr-poll --id ID | logout
  devices-refresh | devices-clear
  device-update --id ID [--joined 0|1] [--whole-house 0|1] [--volume N]
                [--delay MS] [--format auto|mp3|flac|wav|pcm] [--muted 0|1]
  settings [--name NAME] [--format F] [--mode whole_house|single]
           [--selected ID] [--volume-mode independent|linked]
  control --action play_url|play|pause|stop|volume [--route ROUTE]
          [--url URL] [--volume N] [--audio-id ID]
  password --enabled 0|1 [--password NEW] [--current CURRENT]
  diagnostics-export`)
}

func resolveCtlTarget(runtimePath, addr, dataDir string) (string, string) {
	var rt ctlRuntime
	if data, err := os.ReadFile(runtimePath); err == nil {
		_ = json.Unmarshal(data, &rt)
	}
	if dataDir == "" {
		dataDir = os.Getenv("MICAST_DATA_DIR")
	}
	if dataDir == "" {
		dataDir = rt.DataDir
	}
	if dataDir == "" {
		dataDir = "/etc/micast-go"
	}
	if addr == "" {
		addr = os.Getenv("MICAST_CTL_ADDR")
	}
	if addr == "" {
		addr = rt.Addr
	}
	if addr == "" {
		addr = "127.0.0.1:42310"
	}
	addr = strings.TrimPrefix(addr, "http://")
	addr = strings.TrimSuffix(addr, "/")
	// The init script stores the directed connect address. Accept a wildcard
	// listen address as well so the flag remains forgiving.
	if host, port, err := splitHostPort(addr); err == nil && (host == "" || host == "0.0.0.0" || host == "::" || host == "[::]") {
		addr = "127.0.0.1:" + port
	}
	return addr, dataDir
}

func splitHostPort(value string) (string, string, error) {
	idx := strings.LastIndex(value, ":")
	if idx < 0 || idx == len(value)-1 {
		return "", "", errors.New("无效地址")
	}
	return strings.Trim(value[:idx], "[]"), value[idx+1:], nil
}

func newCtlClient(addr, dataDir string) (*ctlClient, error) {
	raw, err := os.ReadFile(filepath.Join(dataDir, "access.key"))
	if err != nil {
		return nil, fmt.Errorf("无法读取管理密钥 %s: %w", filepath.Join(dataDir, "access.key"), err)
	}
	if len(raw) != 32 {
		return nil, errors.New("管理密钥长度无效")
	}
	return &ctlClient{
		base: "http://" + addr,
		key:  hex.EncodeToString(raw),
		http: &http.Client{Timeout: 45 * time.Second},
	}, nil
}

func (c *ctlClient) request(method, path string, body any, wantRaw bool) ([]byte, error) {
	var reader io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		reader = bytes.NewReader(data)
	}
	req, err := http.NewRequest(method, c.base+path, reader)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+c.key)
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("无法连接 MiCast Go 服务: %w", err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		var parsed ctlError
		if json.Unmarshal(data, &parsed) == nil && parsed.Error != "" {
			return nil, errors.New(parsed.Error)
		}
		return nil, fmt.Errorf("管理接口返回 HTTP %d", resp.StatusCode)
	}
	if wantRaw {
		return data, nil
	}
	if !json.Valid(data) {
		return nil, errors.New("管理接口返回了无效的 JSON")
	}
	return data, nil
}

func (c *ctlClient) dispatch(command string, args []string) ([]byte, error) {
	switch command {
	case "ping":
		return c.request("GET", "/healthz", nil, false)
	case "status":
		return c.request("GET", "/api/status", nil, false)
	case "access":
		return c.request("GET", "/api/access", nil, false)
	case "routes":
		return c.request("GET", "/api/routes", nil, false)
	case "diagnostics":
		return c.request("GET", "/api/diagnostics", nil, false)
	case "diagnostics-export":
		return c.request("POST", "/api/diagnostics/export", nil, false)
	case "playback":
		fs := ctlFlagSet("playback")
		route := fs.String("route", "", "投送入口 ID")
		if err := parseCtlFlags(fs, args); err != nil {
			return nil, err
		}
		path := "/api/playback"
		if *route != "" {
			path += "?route=" + url.QueryEscape(*route)
		}
		return c.request("GET", path, nil, false)
	case "qr-start":
		if err := parseCtlFlags(ctlFlagSet("qr-start"), args); err != nil {
			return nil, err
		}
		return c.request("POST", "/api/account/qr", nil, false)
	case "qr-image":
		fs := ctlFlagSet("qr-image")
		id := fs.String("id", "", "二维码会话 ID")
		if err := parseCtlFlags(fs, args); err != nil {
			return nil, err
		}
		if *id == "" {
			return nil, errors.New("缺少 --id")
		}
		png, err := c.request("GET", "/api/account/qr/"+url.PathEscape(*id)+"/image", nil, true)
		if err != nil {
			return nil, err
		}
		return json.Marshal(map[string]string{"image": "data:image/png;base64," + base64.StdEncoding.EncodeToString(png)})
	case "qr-poll":
		fs := ctlFlagSet("qr-poll")
		id := fs.String("id", "", "二维码会话 ID")
		if err := parseCtlFlags(fs, args); err != nil {
			return nil, err
		}
		if *id == "" {
			return nil, errors.New("缺少 --id")
		}
		return c.request("POST", "/api/account/qr/"+url.PathEscape(*id)+"/poll", nil, false)
	case "logout":
		if err := parseCtlFlags(ctlFlagSet("logout"), args); err != nil {
			return nil, err
		}
		return c.request("DELETE", "/api/account", nil, false)
	case "devices-refresh":
		if err := parseCtlFlags(ctlFlagSet("devices-refresh"), args); err != nil {
			return nil, err
		}
		return c.request("POST", "/api/devices/refresh", nil, false)
	case "devices-clear":
		if err := parseCtlFlags(ctlFlagSet("devices-clear"), args); err != nil {
			return nil, err
		}
		return c.request("DELETE", "/api/devices", nil, false)
	case "device-update":
		return c.deviceUpdate(args)
	case "settings":
		return c.updateSettings(args)
	case "control":
		return c.control(args)
	case "password":
		return c.password(args)
	default:
		return nil, fmt.Errorf("未知命令: %s", command)
	}
}

func ctlFlagSet(name string) *flag.FlagSet {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	return fs
}

func parseCtlFlags(fs *flag.FlagSet, args []string) error {
	if err := fs.Parse(args); err != nil {
		return errors.New("参数无效: " + err.Error())
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("无法识别的参数: %s", strings.Join(fs.Args(), " "))
	}
	return nil
}

func parseTriState(value string) (*bool, error) {
	if value == "" {
		return nil, nil
	}
	parsed, err := strconv.ParseBool(value)
	if err != nil {
		return nil, fmt.Errorf("无效的布尔值: %s", value)
	}
	return &parsed, nil
}

func (c *ctlClient) deviceUpdate(args []string) ([]byte, error) {
	fs := ctlFlagSet("device-update")
	id := fs.String("id", "", "音箱 ID")
	joined := fs.String("joined", "", "0 或 1")
	whole := fs.String("whole-house", "", "0 或 1")
	volume := fs.String("volume", "", "0-100")
	delay := fs.String("delay", "", "0-5000 毫秒")
	format := fs.String("format", "", "auto|mp3|flac|wav|pcm")
	muted := fs.String("muted", "", "0 或 1")
	if err := parseCtlFlags(fs, args); err != nil {
		return nil, err
	}
	if *id == "" {
		return nil, errors.New("缺少 --id")
	}
	body := map[string]any{}
	for key, raw := range map[string]string{"joined": *joined, "whole_house": *whole, "muted": *muted} {
		value, err := parseTriState(raw)
		if err != nil {
			return nil, err
		}
		if value != nil {
			body[key] = *value
		}
	}
	if *volume != "" {
		value, err := strconv.Atoi(*volume)
		if err != nil || value < 0 || value > 100 {
			return nil, errors.New("音量须为 0～100 的整数")
		}
		body["volume"] = value
	}
	if *delay != "" {
		value, err := strconv.Atoi(*delay)
		if err != nil || value < 0 || value > 5000 {
			return nil, errors.New("延迟须为 0～5000 的整数毫秒")
		}
		body["delay_ms"] = value
	}
	if *format != "" {
		switch *format {
		case "auto", "mp3", "flac", "wav", "pcm":
			body["format"] = *format
		default:
			return nil, errors.New("无效的输出格式")
		}
	}
	if len(body) == 0 {
		return nil, errors.New("没有需要修改的字段")
	}
	return c.request("PATCH", "/api/devices/"+url.PathEscape(*id), body, false)
}

// updateSettings mirrors the PUT /api/settings contract: the endpoint replaces
// the complete settings block, so unspecified fields are taken from the
// current snapshot before sending.
func (c *ctlClient) updateSettings(args []string) ([]byte, error) {
	fs := ctlFlagSet("settings")
	name := fs.String("name", "", "全屋播放名称")
	format := fs.String("format", "", "mp3|flac|wav|pcm")
	mode := fs.String("mode", "", "whole_house|single")
	selected := fs.String("selected", "", "单台模式下的音箱 ID")
	volumeMode := fs.String("volume-mode", "", "independent|linked")
	if err := parseCtlFlags(fs, args); err != nil {
		return nil, err
	}
	raw, err := c.request("GET", "/api/status", nil, false)
	if err != nil {
		return nil, err
	}
	var status struct {
		Config struct {
			Equalizer struct {
				Enabled bool    `json:"enabled"`
				Bass    float64 `json:"bass"`
				Mid     float64 `json:"mid"`
				Treble  float64 `json:"treble"`
			} `json:"equalizer"`
			VolumeMode string `json:"volume_mode"`
			Name       string `json:"name"`
			Mode       string `json:"mode"`
			Selected   string `json:"selected"`
			Format     string `json:"format"`
		} `json:"config"`
	}
	if err := json.Unmarshal(raw, &status); err != nil {
		return nil, err
	}
	current := status.Config
	next := map[string]any{
		"mode":        current.Mode,
		"selected":    current.Selected,
		"name":        current.Name,
		"format":      current.Format,
		"volume_mode": current.VolumeMode,
		"equalizer":   current.Equalizer,
	}
	if *name != "" {
		next["name"] = *name
	}
	if *format != "" {
		switch *format {
		case "mp3", "flac", "wav", "pcm":
			next["format"] = *format
		default:
			return nil, errors.New("无效的输出格式")
		}
	}
	if *mode != "" {
		if *mode != "whole_house" && *mode != "single" {
			return nil, errors.New("无效的播放模式")
		}
		next["mode"] = *mode
	}
	if *selected != "" {
		next["selected"] = *selected
	}
	if *volumeMode != "" {
		if *volumeMode != "independent" && *volumeMode != "linked" {
			return nil, errors.New("无效的手机音量模式")
		}
		next["volume_mode"] = *volumeMode
	}
	return c.request("PUT", "/api/settings", next, false)
}

func (c *ctlClient) control(args []string) ([]byte, error) {
	fs := ctlFlagSet("control")
	route := fs.String("route", "", "投送入口 ID")
	action := fs.String("action", "", "play_url|play|pause|stop|volume")
	rawURL := fs.String("url", "", "音频地址")
	audioID := fs.String("audio-id", "", "音频 ID（可选）")
	volume := fs.Int("volume", -1, "音量 0-100")
	if err := parseCtlFlags(fs, args); err != nil {
		return nil, err
	}
	switch *action {
	case "play_url", "play", "pause", "stop":
	case "volume":
		if *volume < 0 || *volume > 100 {
			return nil, errors.New("音量须为 0～100")
		}
	default:
		return nil, errors.New("无效的播放操作")
	}
	body := map[string]any{
		"route":    *route,
		"action":   *action,
		"url":      *rawURL,
		"audio_id": *audioID,
		"volume":   *volume,
	}
	return c.request("POST", "/api/control", body, false)
}

func (c *ctlClient) password(args []string) ([]byte, error) {
	fs := ctlFlagSet("password")
	enabled := fs.String("enabled", "", "0 关闭密码 1 开启密码")
	password := fs.String("password", "", "新密码")
	current := fs.String("current", "", "当前密码")
	if err := parseCtlFlags(fs, args); err != nil {
		return nil, err
	}
	if *enabled == "" {
		return nil, errors.New("缺少 --enabled")
	}
	value, err := parseTriState(*enabled)
	if err != nil {
		return nil, err
	}
	body := map[string]any{
		"enabled":          *value,
		"password":         *password,
		"current_password": *current,
	}
	return c.request("PUT", "/api/access", body, false)
}
