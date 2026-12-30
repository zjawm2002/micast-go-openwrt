'use strict';
'require view';
'require form';
'require ui';
'require dom';
'require view.micast-go.common as common';

return view.extend({
	load: function() {
		return common.call(common.rpc.overview);
	},

	render: function(data) {
		this.overview = (data && !data.error) ? data : { running: false, error: (data && data.error) || '', status: {}, access: {}, routes: [] };

		let m, s, o;
		m = new form.Map('micast-go', '小米音箱投屏 - 服务设置',
			'修改服务参数后点击“保存并应用”，服务会自动重启。播放名称、默认格式与管理密码在页面下方的“播放与访问设置”中修改。');
		s = m.section(form.TypedSection, 'micast_go', '运行参数');
		s.anonymous = true;

		o = s.option(form.Flag, 'enabled', '启用服务',
			'关闭后不启动 MiCast Go 守护进程，已有的投送入口全部停止。');
		o.default = '1';
		o.rmempty = false;

		o = s.option(form.Value, 'interface', 'LAN 接口',
			'用于确定音箱与手机可访问的本机 IPv4 地址（advertise IP），并作为 SSDP 组播接口；通常是 lan。');
		o.default = 'lan';
		o.rmempty = false;
		o.placeholder = 'lan';

		o = s.option(form.Value, 'advertise_ip', '手工指定广播地址',
			'留空自动读取上面接口的 IPv4 地址。多 LAN、桥接或旁路由等自动识别不正确时再填写。');
		o.optional = true;
		o.datatype = 'ip4addr';
		o.placeholder = '例如 192.168.1.1';

		o = s.option(form.Value, 'listen', '管理页与音频流监听地址', '默认 0.0.0.0:42310，供 LAN 内的手机、音箱和管理页访问。');
		o.default = '0.0.0.0:42310';
		o.rmempty = false;

		o = s.option(form.Value, 'airplay_listen', 'AirPlay 监听地址', '经典 AirPlay（RAOP）入口默认监听 0.0.0.0:42510。');
		o.default = '0.0.0.0:42510';
		o.rmempty = false;

		o = s.option(form.Value, 'data_dir', '数据目录',
			'保存 config.json、access.key、米家登录凭据（加密）等，已列入 sysupgrade 保留清单。');
		o.default = '/etc/micast-go';
		o.rmempty = false;

		o = s.option(form.Value, 'cache_dir', '媒体缓存目录',
			'MP3/FLAC/WAV/OGG/AAC 直接流式解码，不写入缓存；只有需要随机定位的 MP4/M4A 临时落盘（单曲上限 200 MiB），播放结束或下次启动时清理。默认在 tmpfs，不磨损闪存。');
		o.default = '/tmp/micast-go/cache';
		o.rmempty = false;

		o = s.option(form.Value, 'ffmpeg', 'FFmpeg 音频运行时', '随包提供的静态音频版 FFmpeg，负责解码与 MP3/FLAC/WAV 转码。');
		o.default = '/usr/libexec/micast-go/ffmpeg';
		o.rmempty = false;

		o = s.option(form.Value, 'log_file', '日志文件', '写入运行日志，超过 5 MiB 轮转为 .1；同时保留 syslog 输出。');
		o.default = '/var/log/micast-go.log';
		o.rmempty = false;

		o = s.option(form.Value, 'gomemlimit', 'Go 内存软上限', '通过 GOMEMLIMIT 限制 Go 运行时内存（同时启用 GOGC=50）。128–256 MiB 内存的路由器建议 16–32 MiB，默认 24MiB；设置过大在投屏时可能触发 OOM。');
		o.default = '24MiB';
		o.rmempty = false;

		const extra = this.buildExtra();
		return m.render().then(function(formNode) {
			return E('div', {}, [ formNode, extra ]);
		});
	},

	buildExtra: function() {
		const self = this;
		const st = this.overview.status || {};
		const cfg = st.config || {};
		const access = this.overview.access || {};

		const nameInput = E('input', { 'type': 'text', 'class': 'cbi-input-text', 'maxlength': '100', 'value': cfg.name || 'MiCast Go' });
		const formatSelect = E('select', { 'class': 'cbi-input-select' },
			[ [ 'mp3', 'MP3' ], [ 'flac', 'FLAC' ], [ 'wav', 'WAV' ], [ 'pcm', 'PCM' ] ].map(function(opt) {
				return E('option', { 'value': opt[0], 'selected': (cfg.format === opt[0]) ? 'selected' : null }, opt[1]);
			}));
		const volumeModeSelect = E('select', { 'class': 'cbi-input-select' },
			[ [ 'independent', '独立音量（每台音箱各自记忆）' ], [ 'linked', '联动音量（手机音量同步到全部音箱）' ] ].map(function(opt) {
				return E('option', { 'value': opt[0], 'selected': ((cfg.volume_mode || 'independent') === opt[0]) ? 'selected' : null }, opt[1]);
			}));

		const savePlayback = function() {
			const name = nameInput.value.trim();
			if (!name) {
				common.notify('名称不能为空', 'warning');
				return Promise.resolve();
			}
			return common.call(common.rpc.updateSettings, name, formatSelect.value, '', '', volumeModeSelect.value).then(function(res) {
				common.notifyResult(res, '播放设置已保存');
				return self.reloadOverview();
			});
		};

		const requireSelect = E('select', { 'class': 'cbi-input-select' }, [
			E('option', { 'value': 'off', 'selected': access.required ? null : 'selected' }, '免密码访问'),
			E('option', { 'value': 'on', 'selected': access.required ? 'selected' : null }, '需要管理密码')
		]);
		const currentInput = E('input', { 'type': 'password', 'class': 'cbi-input-text', 'autocomplete': 'current-password', 'placeholder': '当前密码' });
		const newInput = E('input', { 'type': 'password', 'class': 'cbi-input-text', 'autocomplete': 'new-password', 'placeholder': '至少 8 位' });
		const currentRow = E('div', { 'style': 'margin-top:8px' + (access.required ? '' : ';display:none') }, [ '当前密码：', currentInput ]);
		const newRow = E('div', { 'style': 'margin-top:8px' + (access.required ? ';display:none' : '') }, [ '新密码：', newInput ]);
		requireSelect.addEventListener('change', function() {
			const on = requireSelect.value === 'on';
			newRow.style.display = on ? '' : 'none';
		});

		const saveAccess = function() {
			const enabled = requireSelect.value === 'on';
			const password = newInput.value;
			const current = currentInput.value;
			if (enabled && !access.required && password.length < 8) {
				common.notify('新密码至少 8 位', 'warning');
				return Promise.resolve();
			}
			return common.call(common.rpc.password, enabled ? '1' : '0', password, current).then(function(res) {
				if (res && res.error) {
					common.notify(res.error, 'danger');
					return;
				}
				newInput.value = '';
				currentInput.value = '';
				common.notify(enabled ? '已开启管理密码（独立管理页生效）' : '已关闭管理密码', 'info');
				return self.reloadOverview();
			});
		};

		this.playbackInputs = { name: nameInput, format: formatSelect, volumeMode: volumeModeSelect };
		this.accessInputs = { require: requireSelect, current: currentInput, fresh: newInput, currentRow: currentRow, newRow: newRow };

		return E('div', { 'class': 'micast-go-settings-extra' }, [
			E('div', { 'class': 'cbi-section' }, [
				E('h3', {}, '播放与访问设置'),
				E('div', { 'class': 'cbi-section-descr' }, '这些设置保存在 MiCast Go 的配置中，修改后立即生效，无需重启服务。'),
				E('div', { 'class': 'cbi-value' }, [
					E('label', { 'class': 'cbi-value-title' }, '全屋播放名称'),
					E('div', { 'class': 'cbi-value-field' }, [ nameInput, E('div', { 'class': 'cbi-value-description' }, '出现在 DLNA / AirPlay 列表中的全屋入口名称。') ])
				]),
				E('div', { 'class': 'cbi-value' }, [
					E('label', { 'class': 'cbi-value-title' }, '默认输出格式'),
					E('div', { 'class': 'cbi-value-field' }, [ formatSelect, E('div', { 'class': 'cbi-value-description' }, '所有音箱的默认格式；单台音箱可在概览页单独覆盖。') ])
				]),
				E('div', { 'class': 'cbi-value' }, [
					E('label', { 'class': 'cbi-value-title' }, '手机音量模式'),
					E('div', { 'class': 'cbi-value-field' }, [ volumeModeSelect ])
				]),
				E('div', { 'style': 'margin-top:8px' }, common.actionButton('保存播放设置', 'cbi-button-action', savePlayback))
			]),
			E('div', { 'class': 'cbi-section' }, [
				E('h3', {}, '独立管理页访问密码'),
				E('div', { 'class': 'cbi-section-descr' },
					'独立管理页（' + ((this.overview.runtime || {}).url || 'http://路由器IP:42310') + '）可设置访问密码，防止同网段设备直接打开管理页。LuCI 通过本机密钥访问，不受此密码影响。'),
				E('div', { 'class': 'cbi-value' }, [
					E('label', { 'class': 'cbi-value-title' }, '访问方式'),
					E('div', { 'class': 'cbi-value-field' }, [ requireSelect ])
				]),
				currentRow,
				newRow,
				E('div', { 'style': 'margin-top:8px' }, common.actionButton('保存访问设置', 'cbi-button-action', saveAccess))
			])
		]);
	},

	reloadOverview: function() {
		return common.call(common.rpc.overview).then(L.bind(function(res) {
			if (res && !res.error) {
				this.overview = res;
				const cfg = (res.status && res.status.config) || {};
				const access = res.access || {};
				const p = this.playbackInputs, a = this.accessInputs;
				if (p) {
					p.name.value = cfg.name || 'MiCast Go';
					p.format.value = cfg.format || 'mp3';
					p.volumeMode.value = cfg.volume_mode || 'independent';
				}
				if (a) {
					a.require.value = access.required ? 'on' : 'off';
					a.currentRow.style.display = access.required ? '' : 'none';
					a.newRow.style.display = a.require.value === 'on' ? '' : 'none';
				}
			}
		}, this));
	}
});
