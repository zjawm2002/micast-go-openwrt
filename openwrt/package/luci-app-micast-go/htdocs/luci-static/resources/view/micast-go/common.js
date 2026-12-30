'use strict';
'require baseclass';
'require rpc';
'require ui';

/* 共享的 RPC 声明与界面辅助函数。 */

const rpcMethods = {
	overview: rpc.declare({ object: 'luci.micast', method: 'overview' }),
	qrStart: rpc.declare({ object: 'luci.micast', method: 'qr_start' }),
	qrImage: rpc.declare({ object: 'luci.micast', method: 'qr_image', params: ['id'] }),
	qrPoll: rpc.declare({ object: 'luci.micast', method: 'qr_poll', params: ['id'] }),
	logout: rpc.declare({ object: 'luci.micast', method: 'logout' }),
	refreshDevices: rpc.declare({ object: 'luci.micast', method: 'refresh_devices' }),
	updateDevice: rpc.declare({
		object: 'luci.micast', method: 'update_device',
		params: ['id', 'joined', 'whole_house', 'volume', 'delay_ms', 'format', 'muted']
	}),
	updateSettings: rpc.declare({
		object: 'luci.micast', method: 'update_settings',
		params: ['name', 'format', 'mode', 'selected', 'volume_mode']
	}),
	control: rpc.declare({
		object: 'luci.micast', method: 'control',
		params: ['route', 'action', 'url', 'volume', 'audio_id']
	}),
	password: rpc.declare({
		object: 'luci.micast', method: 'password',
		params: ['enabled', 'password', 'current_password']
	}),
	service: rpc.declare({ object: 'luci.micast', method: 'service', params: ['action'] }),
	log: rpc.declare({ object: 'luci.micast', method: 'log', params: ['lines'] }),
	logClear: rpc.declare({ object: 'luci.micast', method: 'log_clear' })
};

const accountLabels = {
	disconnected: '尚未登录',
	stored: '登录已保存',
	connected: '已连接',
	unstable: '连接暂时不可用，登录已保存',
	expired: '登录已过期'
};

const stateLabels = {
	connected: '已连接，等待投送',
	stopped: '等待投送',
	playing: '正在播放',
	paused: '已暂停',
	transitioning: '正在准备',
	error: '播放失败',
	waiting_for_speakers: '等待音箱取流'
};

function call(fn) {
	const args = Array.prototype.slice.call(arguments, 1);
	return Promise.resolve().then(function() {
		return fn.apply(null, args);
	}).catch(function(err) {
		return { error: (err && err.message) || String(err) };
	});
}

function notify(message, type) {
	ui.addNotification(null, E('p', {}, [ message ]), type || 'info');
}

function notifyResult(res, okMessage) {
	if (res && res.error) {
		notify(res.error, 'danger');
		return false;
	}
	if (okMessage)
		notify(okMessage, 'info');
	return true;
}

/* 生成一个带禁用状态的按钮，处理函数可以是异步的。 */
function actionButton(label, cls, handler) {
	return E('button', {
		'type': 'button',
		'class': 'btn cbi-button ' + (cls || 'cbi-button-neutral'),
		'click': function(ev) {
			const node = ev.currentTarget || ev.target;
			if (node.disabled)
				return;
			node.disabled = true;
			Promise.resolve().then(function() {
				return handler(ev);
			}).catch(function(err) {
				notify((err && err.message) || String(err), 'danger');
			}).then(function() {
				node.disabled = false;
			});
		}
	}, label);
}

function formatTime(seconds) {
	let total = Math.max(0, Math.floor(Number(seconds) || 0));
	const h = Math.floor(total / 3600);
	const m = Math.floor((total % 3600) / 60);
	const s = total % 60;
	const pad = function(n) { return (n < 10 ? '0' : '') + n; };
	return (h > 0 ? h + ':' + pad(m) : m) + ':' + pad(s);
}

function copyText(text) {
	const done = function(ok) {
		notify(ok ? '已复制到剪贴板' : '复制失败，请手动选择文本复制', ok ? 'info' : 'warning');
	};
	if (navigator.clipboard && navigator.clipboard.writeText) {
		navigator.clipboard.writeText(text).then(function() { done(true); }, function() { done(false); });
		return;
	}
	try {
		const area = E('textarea', { 'style': 'position:fixed;left:-9999px;top:0' }, [ text ]);
		document.body.appendChild(area);
		area.select();
		done(document.execCommand && document.execCommand('copy'));
		document.body.removeChild(area);
	} catch (e) {
		done(false);
	}
}

/* 播放状态的一行文字描述。 */
function playbackText(playback) {
	if (!playback)
		return stateLabels.stopped;
	const state = playback.activity || playback.state || 'stopped';
	if (state === 'connected')
		return stateLabels.connected;
	const title = [ playback.track && playback.track.title, playback.track && playback.track.artist ]
		.filter(Boolean).join(' / ');
	if (title)
		return (stateLabels[state] || state) + ' · ' + title;
	return stateLabels[state] || state;
}

/* 是否为正在进行的会话（用于显示暂停/停止按钮）。 */
function isActive(playback) {
	return playback && playback.state && playback.state !== 'stopped';
}

/* 只读文本框 + 复制按钮，用于展示 DLNA 描述地址等。 */
function copyField(label, value) {
	if (!value)
		return E('span', { 'class': 'micast-muted' }, '—');
	return E('span', { 'class': 'micast-copy' }, [
		E('input', {
			'type': 'text', 'readonly': 'readonly', 'value': value,
			'class': 'cbi-input-text',
			'style': 'width:auto;max-width:340px;font-family:monospace;font-size:12px',
			'click': function(ev) { ev.currentTarget.select(); }
		}),
		' ',
		actionButton('复制', 'cbi-button-neutral', function() { copyText(value); })
	]);
}

return baseclass.extend({
	rpc: rpcMethods,
	call: call,
	notify: notify,
	notifyResult: notifyResult,
	actionButton: actionButton,
	formatTime: formatTime,
	copyText: copyText,
	playbackText: playbackText,
	isActive: isActive,
	copyField: copyField,
	accountLabels: accountLabels,
	stateLabels: stateLabels,
	accountLabel: function(status) { return accountLabels[status] || status || '未知'; },
	stateLabel: function(state) { return stateLabels[state] || state || '未知'; }
});
