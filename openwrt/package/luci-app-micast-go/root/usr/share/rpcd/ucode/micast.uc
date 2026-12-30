#!/usr/bin/env ucode
// SPDX-License-Identifier: MIT
//
// micast.uc — rpcd ucode 插件（ubus 对象 luci.micast）。
// LuCI 视图只通过这里访问 MiCast Go：所有调用都落到 `micast-go ctl`，再由 ctl
// 以本机管理密钥调用 127.0.0.1 上的管理 API。这里不直接读写配置文件。

'use strict';

import * as fs from 'fs';

const CTL = getenv('MICAST_GO_CTL') || '/usr/bin/micast-go';
const INIT = getenv('MICAST_GO_INIT') || '/etc/init.d/micast-go';
const RUNTIME_FILE = getenv('MICAST_RUNTIME_FILE') || '/var/run/micast-go/runtime.json';

function shq(value) {
	return "'" + replace('' + value, "'", "'\\''") + "'";
}

function shell(argv) {
	let cmd = '';
	for (let i = 0; i < length(argv); i++)
		cmd = cmd + (i > 0 ? ' ' : '') + shq(argv[i]);
	return cmd;
}

function argOf(req, name) {
	let value = (req != null && req.args != null) ? req.args[name] : null;
	if (value == null) return '';
	return '' + value;
}

function runCtl(args) {
	let argv = [CTL, 'ctl', '--runtime', RUNTIME_FILE];
	for (let i = 0; i < length(args); i++) push(argv, args[i]);

	let p = fs.popen(shell(argv) + ' 2>/dev/null', 'r');
	if (!p) return { error: '无法执行 ' + CTL };

	let out = p.read('all') || '';
	let code = p.close();
	let parsed = null;
	if (length(out) > 0) {
		try { parsed = json(out); } catch (e) { parsed = null; }
	}
	if (parsed == null) {
		let message = trim(out);
		if (!length(message)) message = '命令执行失败（退出码 ' + code + '）';
		return { error: message };
	}
	return parsed;
}

function runtimeInfo() {
	let rt = null;
	if (fs.access(RUNTIME_FILE)) {
		try { rt = json(fs.readfile(RUNTIME_FILE)); } catch (e) { rt = null; }
	}
	return rt || {};
}

function flagArgs(base, req, mapping) {
	let argv = base;
	for (let key in mapping) {
		let value = argOf(req, key);
		if (length(value) > 0) {
			push(argv, mapping[key]);
			push(argv, value);
		}
	}
	return argv;
}

const methods = {
	overview: {
		call: function() {
			let rt = runtimeInfo();
			let status = runCtl(['status']);
			if (status.error != null)
				return { running: false, runtime: rt, error: status.error };

			let routes = runCtl(['routes']);
			let access = runCtl(['access']);
			let hasRoutesError = routes.error != null;
			let hasAccessError = access.error != null;
			return {
				running: true,
				runtime: rt,
				status: status,
				routes: hasRoutesError ? [] : routes,
				routes_error: hasRoutesError ? routes.error : '',
				access: hasAccessError ? {} : access
			};
		}
	},

	qr_start: {
		call: function() {
			return runCtl(['qr-start']);
		}
	},

	qr_image: {
		args: { id: '' },
		call: function(req) {
			let id = argOf(req, 'id');
			if (!length(id)) return { error: '缺少二维码会话 ID' };
			return runCtl(['qr-image', '--id', id]);
		}
	},

	qr_poll: {
		args: { id: '' },
		call: function(req) {
			let id = argOf(req, 'id');
			if (!length(id)) return { error: '缺少二维码会话 ID' };
			return runCtl(['qr-poll', '--id', id]);
		}
	},

	logout: {
		call: function() {
			return runCtl(['logout']);
		}
	},

	refresh_devices: {
		call: function() {
			return runCtl(['devices-refresh']);
		}
	},

	clear_devices: {
		call: function() {
			return runCtl(['devices-clear']);
		}
	},

	update_device: {
		args: {
			id: '',
			joined: '',
			whole_house: '',
			volume: '',
			delay_ms: '',
			format: '',
			muted: ''
		},
		call: function(req) {
			let id = argOf(req, 'id');
			if (!length(id)) return { error: '缺少音箱 ID' };
			let argv = flagArgs(['device-update', '--id', id], req, {
				joined: '--joined',
				whole_house: '--whole-house',
				volume: '--volume',
				delay_ms: '--delay',
				format: '--format',
				muted: '--muted'
			});
			return runCtl(argv);
		}
	},

	update_settings: {
		args: { name: '', format: '', mode: '', selected: '', volume_mode: '' },
		call: function(req) {
			let argv = flagArgs(['settings'], req, {
				name: '--name',
				format: '--format',
				mode: '--mode',
				selected: '--selected',
				volume_mode: '--volume-mode'
			});
			if (length(argv) <= 1) return { error: '没有需要保存的设置' };
			return runCtl(argv);
		}
	},

	control: {
		args: { route: '', action: '', url: '', volume: '', audio_id: '' },
		call: function(req) {
			let action = argOf(req, 'action');
			if (!length(action)) return { error: '缺少播放操作' };
			let argv = flagArgs(['control', '--action', action], req, {
				route: '--route',
				url: '--url',
				volume: '--volume',
				audio_id: '--audio-id'
			});
			return runCtl(argv);
		}
	},

	password: {
		args: { enabled: '', password: '', current_password: '' },
		call: function(req) {
			let enabled = argOf(req, 'enabled');
			if (enabled == 'true' || enabled == '1') enabled = '1';
			else enabled = '0';
			let argv = flagArgs(['password', '--enabled', enabled], req, {
				password: '--password',
				current_password: '--current'
			});
			return runCtl(argv);
		}
	},

	service: {
		args: { action: '' },
		call: function(req) {
			let action = argOf(req, 'action');
			let allowed = [ 'start', 'stop', 'restart', 'reload' ];
			let valid = false;
			for (let i = 0; i < length(allowed); i++)
				if (allowed[i] == action) valid = true;
			if (!valid) return { error: '无效的服务操作' };

			let p = fs.popen(shq(INIT) + ' ' + shq(action) + ' 2>&1', 'r');
			if (!p) return { error: '无法执行 ' + INIT };
			let out = p.read('all') || '';
			let code = p.close();
			if (code != 0)
				return { error: trim(out) || ('服务操作失败：' + action) };
			return { ok: true, output: trim(out) };
		}
	},

	log: {
		args: { lines: 0 },
		call: function(req) {
			let lines = 200;
			let requested = int(argOf(req, 'lines'));
			if (requested > 0) lines = requested;
			if (lines > 2000) lines = 2000;

			let rt = runtimeInfo();
			let file = rt.log_file || '/var/log/micast-go.log';
			let text = null;
			if (fs.access(file))
				text = fs.readfile(file);

			let source = 'file';
			if (text == null) {
				// 回退到 syslog（procd 的 stdout/stderr 也会进入 logd）
				source = 'syslog';
				let p = fs.popen('logread 2>/dev/null | grep -i micast | tail -n ' + lines, 'r');
				if (p) {
					text = p.read('all') || '';
					p.close();
				}
			}

			let out = [];
			if (text != null) {
				let rows = split(text, '\n');
				let start = (length(rows) > lines) ? (length(rows) - lines) : 0;
				for (let i = start; i < length(rows); i++)
					if (length(trim(rows[i])) > 0)
						push(out, rtrim(rows[i]));
			}
			return { file: file, source: source, lines: out };
		}
	},

	log_clear: {
		call: function() {
			let rt = runtimeInfo();
			let file = rt.log_file || '/var/log/micast-go.log';
			try {
				fs.writefile(file, '');
			} catch (e) {
				return { error: '无法清空日志：' + e };
			}
			return { ok: true };
		}
	}
};

return { 'luci.micast': methods };
