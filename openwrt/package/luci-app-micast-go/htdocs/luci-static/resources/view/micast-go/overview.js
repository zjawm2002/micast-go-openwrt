'use strict';
'require view';
'require poll';
'require dom';
'require ui';
'require view.micast-go.common as common';

function observedText(observed) {
	const parts = [];
	if (observed.volume != null)
		parts.push('音量 ' + observed.volume);
	const labels = { playing: '播放中', paused: '已暂停', stopped: '已停止' };
	if (observed.state)
		parts.push(labels[observed.state] || observed.state);
	return parts.join(' · ') || '已回读';
}

return view.extend({
	load: function() {
		return common.call(common.rpc.overview);
	},

	render: function(data) {
		this.overview = (data && !data.error) ? data : {
			running: false,
			error: (data && data.error) || '无法读取服务状态',
			runtime: {}
		};
		this.qr = null;
		this.linkKey = null;

		const style = E('style', {}, [
			'.micast-muted{opacity:.7;font-size:12px}',
			'.micast-error{color:#c62828}',
			'.micast-badge{display:inline-block;padding:1px 6px;border-radius:9px;font-size:11px;background:rgba(128,128,128,.2)}',
			'.micast-badge.ok{background:rgba(46,125,50,.15);color:#2e7d32}'
		].join('\n'));

		this.nodes = {
			status: E('div'),
			account: E('div'),
			routes: E('div'),
			devices: E('div'),
			link: E('div')
		};

		const root = E('div', { 'class': 'micast-go-overview' }, [
			style,
			E('h2', {}, '小米音箱投屏'),
			E('div', { 'class': 'cbi-section-descr' },
				'MiCast Go：把手机、电脑的 DLNA / AirPlay 音频投送到小米智能音箱，支持单台与全屋播放。'),
			E('div', { 'class': 'cbi-section' }, [ E('h3', {}, '服务状态'), this.nodes.status ]),
			E('div', { 'class': 'cbi-section' }, [ E('h3', {}, '米家账号'), this.nodes.account ]),
			E('div', { 'class': 'cbi-section' }, [ E('h3', {}, '投送入口'), this.nodes.routes ]),
			E('div', { 'class': 'cbi-section' }, [ E('h3', {}, '音箱'), this.nodes.devices ]),
			E('div', { 'class': 'cbi-section' }, [ E('h3', {}, '链接播放'), this.nodes.link ])
		]);

		this.paintLinkPlay();
		this.paint();

		poll.add(L.bind(function() {
			return this.refresh();
		}, this), 3);

		return root;
	},

	refresh: function() {
		return common.call(common.rpc.overview).then(L.bind(function(res) {
			if (res && !res.error) {
				this.overview = res;
			} else if (res) {
				this.overview = {
					running: false,
					error: res.error || '无法连接 MiCast Go 服务',
					runtime: (this.overview && this.overview.runtime) || {}
				};
			}
			this.paint();
		}, this));
	},

	paint: function() {
		const steps = [ 'paintStatus', 'paintAccount', 'paintRoutes', 'paintDevices', 'updateLinkRoutes' ];
		for (let i = 0; i < steps.length; i++) {
			try {
				this[steps[i]]();
			} catch (e) {
				if (window.console) console.error('micast-go: ' + steps[i] + ' failed', e);
			}
		}
	},

	kvTable: function(rows) {
		return E('table', { 'class': 'table' }, rows.map(function(row) {
			return E('tr', { 'class': 'tr' }, [
				E('td', { 'class': 'td left', 'width': '30%' }, E('strong', {}, [ row[0] ])),
				E('td', { 'class': 'td left' }, [ row[1] ])
			]);
		}));
	},

	paintStatus: function() {
		const ov = this.overview || {};
		const rt = ov.runtime || {};
		const rows = [];

		if (!ov.running) {
			rows.push(E('div', { 'class': 'alert-message warning' }, [
				E('strong', {}, '服务未运行'),
				E('br'),
				E('span', {}, [ ov.error || '请检查服务配置与日志。' ])
			]));
		} else {
			const st = ov.status || {};
			rows.push(this.kvTable([
				[ '运行状态', E('span', { 'style': 'color:#2e7d32;font-weight:bold' }, '运行中') ],
				[ '版本', st.version || '—' ],
				[ '管理地址', rt.url ? E('a', { 'href': rt.url, 'target': '_blank', 'rel': 'noopener' }, [ rt.url ]) : '—' ],
				[ '监听地址', (rt.listen || '—') + (rt.airplay_listen ? ' · AirPlay ' + rt.airplay_listen : '') ],
				[ 'LAN 接口', (rt.interface || '—') + (rt.advertise_ip ? ' · ' + rt.advertise_ip : '') ],
				[ '日志文件', rt.log_file || '—' ]
			]));
		}

		rows.push(E('div', { 'style': 'margin-top:10px;display:flex;gap:8px;flex-wrap:wrap' }, [
			ov.running
				? common.actionButton('重启服务', 'cbi-button-action', L.bind(function() { return this.serviceAction('restart'); }, this))
				: common.actionButton('启动服务', 'cbi-button-positive', L.bind(function() { return this.serviceAction('start'); }, this)),
			ov.running
				? common.actionButton('停止服务', 'cbi-button-negative', L.bind(function() { return this.serviceAction('stop'); }, this))
				: '',
			common.actionButton('刷新', 'cbi-button-neutral', L.bind(function() { return this.refresh(); }, this))
		]));

		dom.content(this.nodes.status, rows);
	},

	serviceAction: function(action) {
		return common.call(common.rpc.service, action).then(L.bind(function(res) {
			if (!common.notifyResult(res, action === 'stop' ? '服务已停止' : '操作已完成'))
				return;
			// 给守护进程一点启动时间再刷新状态
			window.setTimeout(L.bind(function() { this.refresh(); }, this), 1500);
		}, this));
	},

	paintAccount: function() {
		const ov = this.overview || {};
		if (!ov.running) {
			dom.content(this.nodes.account, E('p', { 'class': 'micast-muted' }, '服务未运行，无法管理米家账号。'));
			return;
		}
		const st = ov.status || {};
		const account = st.account || {};
		const devices = st.devices || [];
		const hasUser = !!account.user_id;
		const canLogin = [ 'disconnected', 'expired' ].indexOf(account.status) >= 0 || !hasUser;
		const nodes = [
			this.kvTable([
				[ '登录状态', common.accountLabel(account.status) + (account.error ? '（' + account.error + '）' : '') ],
				[ '米家账号', hasUser ? (account.user_id.length > 8 ? account.user_id.substr(0, 4) + '****' + account.user_id.substr(-2) : account.user_id) : '未登录' ],
				[ '已发现音箱', devices.length + ' 台' ]
			]),
			E('div', { 'style': 'margin-top:10px;display:flex;gap:8px;flex-wrap:wrap' }, [
				canLogin ? common.actionButton('扫码登录', 'cbi-button-positive', L.bind(this.startQr, this)) : '',
				hasUser ? common.actionButton('刷新设备', 'cbi-button-action', L.bind(this.refreshDevices, this)) : '',
				hasUser ? common.actionButton('退出账号', 'cbi-button-negative', L.bind(this.logout, this)) : ''
			]),
			E('p', { 'class': 'cbi-value-description' },
				'点击“扫码登录”后用米家 App 扫描二维码并确认。登录凭据加密保存在路由器数据目录，sysupgrade 时保留。')
		];
		dom.content(this.nodes.account, nodes);
	},

	startQr: function() {
		return common.call(common.rpc.qrStart).then(L.bind(function(res) {
			if (res && res.error) {
				common.notify(res.error, 'danger');
				return;
			}
			this.openQrModal(res.id);
		}, this));
	},

	openQrModal: function(id) {
		const self = this;
		this.closeQr();
		this.qr = { id: id, timer: null };

		const statusNode = E('p', { 'style': 'text-align:center;margin:10px 0 0' }, '正在获取二维码…');
		const imageBox = E('div', { 'style': 'display:flex;justify-content:center;min-height:220px;align-items:center' }, E('span', {}, '加载中…'));

		ui.showModal('米家扫码登录', [
			imageBox,
			statusNode,
			E('p', { 'class': 'cbi-value-description', 'style': 'text-align:center' },
				'打开米家 App → 我的 → 右上角“扫一扫”，扫描二维码并在手机上确认登录。'),
			E('div', { 'class': 'button-row', 'style': 'margin-top:12px' }, [
				E('button', {
					'class': 'btn cbi-button cbi-button-neutral',
					'click': function() { self.closeQr(); ui.hideModal(); }
				}, [ '关闭' ])
			])
		]);

		common.call(common.rpc.qrImage, id).then(function(img) {
			if (!self.qr || self.qr.id !== id)
				return;
			if (img && img.error) {
				dom.content(imageBox, E('span', { 'class': 'micast-error' }, [ img.error ]));
				statusNode.textContent = '二维码获取失败';
				return;
			}
			dom.content(imageBox, E('img', {
				'src': img.image, 'width': '240', 'height': '240', 'alt': '米家登录二维码',
				'style': 'background:#fff;padding:8px;border-radius:6px;border:1px solid #ddd'
			}));
			statusNode.textContent = '等待扫码…';
		});

		this.qr.timer = window.setInterval(function() {
			if (!self.qr || self.qr.id !== id)
				return;
			common.call(common.rpc.qrPoll, id).then(function(res) {
				if (!self.qr || self.qr.id !== id)
					return;
				if (res && res.error) {
					statusNode.textContent = '查询失败：' + res.error;
					return;
				}
				if (res.status === 'confirmed') {
					statusNode.textContent = '登录成功，正在刷新设备…';
					self.closeQr();
					ui.hideModal();
					common.notify('米家账号登录成功', 'info');
					common.call(common.rpc.refreshDevices).then(function(r) {
						if (r && r.error)
							common.notify('设备刷新失败：' + r.error, 'warning');
						self.refresh();
					});
				} else if (res.status === 'expired') {
					statusNode.textContent = '二维码已过期，请关闭后重新点击“扫码登录”。';
				} else if (res.status === 'waiting') {
					statusNode.textContent = res.message ? ('等待扫码…（' + res.message + '）') : '等待扫码…';
				} else {
					statusNode.textContent = '状态：' + res.status;
				}
			});
		}, 2500);
	},

	closeQr: function() {
		if (this.qr && this.qr.timer)
			window.clearInterval(this.qr.timer);
		this.qr = null;
	},

	refreshDevices: function() {
		return common.call(common.rpc.refreshDevices).then(L.bind(function(res) {
			common.notifyResult(res, '设备列表已刷新');
			return this.refresh();
		}, this));
	},

	logout: function() {
		if (!window.confirm('确定退出米家账号？退出后已生成的投送入口会被关闭。'))
			return Promise.resolve();
		return common.call(common.rpc.logout).then(L.bind(function(res) {
			common.notifyResult(res, '已退出米家账号');
			return this.refresh();
		}, this));
	},

	paintRoutes: function() {
		const ov = this.overview || {};
		if (!ov.running) {
			dom.content(this.nodes.routes, E('p', { 'class': 'micast-muted' }, '服务未运行。'));
			return;
		}
		if (this.nodes.routes.contains(document.activeElement))
			return;
		const routes = ov.routes || [];
		if (!routes.length) {
			dom.content(this.nodes.routes, E('p', { 'class': 'micast-muted' },
				'暂无投送入口。登录米家账号并在下方启用至少一台音箱后，会自动为每台音箱和全屋播放生成独立的 DLNA / AirPlay 入口。'));
			return;
		}

		const cards = routes.map(L.bind(function(route) {
			const playback = route.playback || {};
			const active = common.isActive(playback);
			let stateText = common.playbackText(playback);
			if (active && playback.position)
				stateText += ' · ' + common.formatTime(playback.position);

			const rows = [
				[ '投送名称', route.name || route.id ],
				[ '类型', route.kind === 'whole_house' ? '全屋播放（全部已加入全屋的音箱）' : '单台音箱' ],
				[ 'DLNA 设备描述', common.copyField('', route.description_url) ]
			];
			if (route.airplay_address)
				rows.push([ 'AirPlay 入口', route.airplay_address ]);
			rows.push([ '协议状态', 'DLNA: ' + (route.dlna || '—') + ' · AirPlay: ' + (route.airplay || '—') ]);
			rows.push([ '播放状态', stateText ]);
			if (playback.error)
				rows.push([ '错误', E('span', { 'class': 'micast-error' }, [ playback.error ]) ]);

			const controls = [];
			if (active) {
				const paused = playback.state === 'paused';
				controls.push(common.actionButton(paused ? '继续' : '暂停', 'cbi-button-action', L.bind(function() {
					return this.sendControl(route.id, paused ? 'play' : 'pause');
				}, this)));
				controls.push(common.actionButton('停止', 'cbi-button-negative', L.bind(function() {
					return this.sendControl(route.id, 'stop');
				}, this)));
			}

			return E('div', {
				'class': 'cbi-section',
				'style': 'margin:10px 0;padding:8px 10px;border:1px solid rgba(128,128,128,.25);border-radius:6px'
			}, [
				this.kvTable(rows),
				controls.length ? E('div', { 'style': 'display:flex;gap:8px;flex-wrap:wrap;margin-top:6px' }, controls) : ''
			]);
		}, this));

		dom.content(this.nodes.routes, cards);
	},

	paintDevices: function() {
		const ov = this.overview || {};
		if (!ov.running) {
			dom.content(this.nodes.devices, E('p', { 'class': 'micast-muted' }, '服务未运行。'));
			return;
		}
		if (this.nodes.devices.contains(document.activeElement))
			return;
		const devices = (ov.status && ov.status.devices) || [];
		if (!devices.length) {
			dom.content(this.nodes.devices, E('p', { 'class': 'micast-muted' },
				'尚未发现音箱。请先扫码登录米家账号，再点击“刷新设备”。'));
			return;
		}

		const self = this;
		const cards = devices.map(function(device) {
			const name = device.name || device.id;
			const joined = !!device.joined;
			const format = device.format || 'auto';
			const currentVolume = (device.current_volume != null) ? device.current_volume : device.volume;

			const rows = [];
			rows.push(E('tr', { 'class': 'tr' }, [
				E('td', { 'class': 'td left', 'width': '30%' }, [
					E('strong', {}, [ name ]), E('br'),
					E('span', { 'class': 'micast-muted' }, [ device.hardware || device.id ])
				]),
				E('td', { 'class': 'td left' }, [
					E('span', { 'class': 'micast-badge ' + (device.discovered ? 'ok' : '') }, [ device.discovered ? '已发现' : '未发现' ]),
					' ',
					E('span', { 'class': 'micast-muted' }, [ (device.observed && device.observed.at)
						? ('音箱回报：' + observedText(device.observed))
						: ('配置音量 ' + device.volume) ])
				])
			]));

			const joinedCheckbox = E('input', {
				'type': 'checkbox', 'checked': joined ? 'checked' : null,
				'change': function(ev) { self.patchDevice(device.id, 'joined', ev.currentTarget.checked); }
			});
			const wholeCheckbox = E('input', {
				'type': 'checkbox', 'checked': device.whole_house ? 'checked' : null,
				'disabled': joined ? null : 'disabled',
				'change': function(ev) { self.patchDevice(device.id, 'whole_house', ev.currentTarget.checked); }
			});
			rows.push(E('tr', { 'class': 'tr' }, [
				E('td', { 'class': 'td left' }, E('label', {}, [ joinedCheckbox, ' 启用投送入口（DLNA / AirPlay）' ])),
				E('td', { 'class': 'td left' }, E('label', {}, [ wholeCheckbox, ' 加入全屋播放' ]))
			]));

			const formatSelect = E('select', {
				'class': 'cbi-input-select',
				'change': function(ev) { self.patchDevice(device.id, 'format', ev.currentTarget.value); }
			}, [ [ 'auto', '默认' ], [ 'mp3', 'MP3' ], [ 'flac', 'FLAC' ], [ 'wav', 'WAV' ], [ 'pcm', 'PCM' ] ].map(function(opt) {
				return E('option', { 'value': opt[0], 'selected': format === opt[0] ? 'selected' : null }, opt[1]);
			}));
			const mutedCheckbox = E('input', {
				'type': 'checkbox', 'checked': device.muted ? 'checked' : null,
				'change': function(ev) { self.patchDevice(device.id, 'muted', ev.currentTarget.checked); }
			});
			const delayInput = E('input', {
				'type': 'number', 'class': 'cbi-input-text', 'min': '0', 'max': '5000', 'step': '10',
				'value': String(device.delay_ms != null ? device.delay_ms : 0), 'style': 'width:90px',
				'change': function(ev) {
					const value = parseInt(ev.currentTarget.value, 10);
					if (isNaN(value) || value < 0 || value > 5000) {
						common.notify('延迟须为 0～5000 毫秒', 'warning');
						ev.currentTarget.value = String(device.delay_ms || 0);
						return;
					}
					self.patchDevice(device.id, 'delay_ms', value);
				}
			});
			rows.push(E('tr', { 'class': 'tr' }, [
				E('td', { 'class': 'td left' }, [ '输出格式 ', formatSelect ]),
				E('td', { 'class': 'td left' }, [ E('label', {}, [ mutedCheckbox, ' 静音' ]), ' ', '延迟(ms) ', delayInput ])
			]));

			const out = E('span', { 'style': 'display:inline-block;min-width:30px' }, [ String(currentVolume) ]);
			const range = E('input', {
				'type': 'range', 'min': '0', 'max': '100', 'step': '1', 'value': String(currentVolume),
				'style': 'vertical-align:middle;max-width:220px',
				'input': function(ev) { out.textContent = ev.currentTarget.value; },
				'change': function(ev) { self.patchDevice(device.id, 'volume', parseInt(ev.currentTarget.value, 10)); }
			});
			rows.push(E('tr', { 'class': 'tr' }, [
				E('td', { 'class': 'td left' }, [ '音量' ]),
				E('td', { 'class': 'td left' }, [ range, ' ', out, ' ', E('span', { 'class': 'micast-muted' }, [ device.muted ? '（已静音）' : '' ]) ])
			]));

			if (device.error)
				rows.push(E('tr', { 'class': 'tr' }, [
					E('td', { 'class': 'td left' }, [ '错误' ]),
					E('td', { 'class': 'td left micast-error' }, [ device.error ])
				]));

			return E('div', {
				'class': 'cbi-section',
				'style': 'margin:10px 0;padding:8px 10px;border:1px solid rgba(128,128,128,.25);border-radius:6px'
			}, E('table', { 'class': 'table' }, rows));
		});

		dom.content(this.nodes.devices, cards);
	},

	patchDevice: function(id, field, value) {
		// rpc 参数顺序：id, joined, whole_house, volume, delay_ms, format, muted
		// rpcd ucode 插件的字符串参数不接受 JSON 布尔/数字，这里统一转成字符串。
		const args = { id: id, joined: undefined, whole_house: undefined, volume: undefined, delay_ms: undefined, format: undefined, muted: undefined };
		if (field === 'joined' || field === 'whole_house' || field === 'muted')
			args[field] = value ? '1' : '0';
		else if (field === 'volume' || field === 'delay_ms')
			args[field] = String(value);
		else
			args[field] = value;
		return common.call(common.rpc.updateDevice, args.id, args.joined, args.whole_house, args.volume, args.delay_ms, args.format, args.muted)
			.then(L.bind(function(res) {
				if (res && res.error)
					common.notify(res.error, 'danger');
				return this.refresh();
			}, this));
	},

	paintLinkPlay: function() {
		this.linkRouteSelect = E('select', { 'class': 'cbi-input-select' });
		this.linkUrlInput = E('input', {
			'type': 'url', 'class': 'cbi-input-text',
			'placeholder': 'http://192.168.1.10/music.mp3',
			'style': 'min-width:260px;flex:1'
		});
		this.linkResult = E('p', { 'class': 'micast-muted', 'style': 'margin:8px 0 0' }, '');

		dom.content(this.nodes.link, [
			E('div', { 'style': 'display:flex;gap:8px;flex-wrap:wrap;align-items:center' }, [
				E('label', {}, '投送入口'),
				this.linkRouteSelect,
				this.linkUrlInput,
				common.actionButton('播放', 'cbi-button-positive', L.bind(this.playUrl, this))
			]),
			this.linkResult,
			E('p', { 'class': 'cbi-value-description' },
				'输入音箱可访问的 HTTP(S) 音频地址（MP3 / FLAC / WAV / M4A 等），由路由器下载并转码后推送到所选入口的音箱。')
		]);
	},

	updateLinkRoutes: function() {
		const routes = ((this.overview || {}).routes) || [];
		const key = routes.map(function(r) { return r.id + '|' + (r.name || ''); }).join(',');
		if (this.linkKey === key)
			return;
		this.linkKey = key;

		const select = this.linkRouteSelect;
		if (!select)
			return;
		const current = select.value;
		dom.content(select, routes.map(function(r) {
			return E('option', { 'value': r.id }, [ (r.kind === 'whole_house' ? '全屋播放 · ' : '单台 · ') + (r.name || r.id) ]);
		}));
		if (routes.some(function(r) { return r.id === current; }))
			select.value = current;
	},

	playUrl: function() {
		const route = this.linkRouteSelect ? this.linkRouteSelect.value : '';
		const url = this.linkUrlInput ? this.linkUrlInput.value.trim() : '';
		if (!route) {
			common.notify('没有可用的投送入口，请先启用音箱', 'warning');
			return Promise.resolve();
		}
		if (!/^https?:\/\//i.test(url)) {
			common.notify('请输入 http:// 或 https:// 开头的音频地址', 'warning');
			return Promise.resolve();
		}
		this.linkResult.textContent = '正在提交播放请求…';
		return common.call(common.rpc.control, route, 'play_url', url, '', '').then(L.bind(function(res) {
			if (res && res.error) {
				this.linkResult.textContent = '播放失败：' + res.error;
				common.notify(res.error, 'danger');
				return;
			}
			const results = (res && res.results) || {};
			const failures = Object.keys(results).filter(function(id) { return results[id] !== 'accepted'; });
			if (failures.length) {
				this.linkResult.textContent = '部分音箱未接受：' + failures.map(function(id) {
					return id + '（' + results[id] + '）';
				}).join('；');
			} else {
				this.linkResult.textContent = '已提交，音箱开始取流后可在“投送入口”查看播放状态。';
			}
			return this.refresh();
		}, this));
	},

	sendControl: function(route, action) {
		return common.call(common.rpc.control, route, action, '', '', '').then(L.bind(function(res) {
			if (!res || !res.error)
				common.notify(action === 'stop' ? '已停止播放' : (action === 'pause' ? '已暂停' : '已继续'), 'info');
			else
				common.notify(res.error, 'danger');
			return this.refresh();
		}, this));
	},

	handleSave: null,
	handleSaveApply: null,
	handleReset: null
});
