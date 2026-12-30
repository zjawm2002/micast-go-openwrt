'use strict';
'require view';
'require poll';
'require dom';
'require ui';
'require view.micast-go.common as common';

return view.extend({
	load: function() {
		return common.call(common.rpc.log, 300);
	},

	render: function(data) {
		this.data = data || {};
		this.auto = true;
		this.meta = E('p', { 'class': 'micast-muted', 'style': 'margin:0 0 6px' }, '');
		this.pre = E('pre', {
			'style': 'max-height:60vh;overflow:auto;white-space:pre-wrap;word-break:break-all;' +
				'font-size:12px;line-height:1.45;margin:0;padding:10px;background:rgba(128,128,128,.08);border-radius:6px;min-height:120px'
		});

		const autoCheck = E('input', {
			'type': 'checkbox', 'checked': 'checked',
			'change': L.bind(function(ev) { this.auto = ev.currentTarget.checked; }, this)
		});

		const root = E('div', {}, [
			E('h2', {}, '小米音箱投屏 - 日志'),
			E('div', { 'class': 'cbi-section' }, [
				E('div', { 'style': 'display:flex;gap:8px;flex-wrap:wrap;align-items:center;margin-bottom:8px' }, [
					common.actionButton('刷新', 'cbi-button-action', L.bind(this.refresh, this)),
					E('label', {}, [ autoCheck, ' 每 5 秒自动刷新' ]),
					common.actionButton('清空日志', 'cbi-button-negative', L.bind(this.clearLog, this))
				]),
				this.meta,
				this.pre
			])
		]);

		this.paint();
		poll.add(L.bind(function() {
			return this.auto ? this.refresh() : Promise.resolve();
		}, this), 5);
		return root;
	},

	paint: function() {
		const data = this.data || {};
		if (data.error) {
			this.meta.textContent = '';
			this.pre.textContent = '读取日志失败：' + data.error;
			return;
		}
		const lines = data.lines || [];
		const source = data.source === 'syslog' ? 'syslog（logread）' : (data.file || '日志文件');
		this.meta.textContent = '日志来源：' + source + ' · 最近 ' + lines.length + ' 行';
		this.pre.textContent = lines.length ? lines.join('\n') : '暂无日志。';
		this.pre.scrollTop = this.pre.scrollHeight;
	},

	refresh: function() {
		return common.call(common.rpc.log, 300).then(L.bind(function(res) {
			this.data = res || {};
			this.paint();
		}, this));
	},

	clearLog: function() {
		return common.call(common.rpc.logClear).then(L.bind(function(res) {
			if (res && res.error) {
				common.notify(res.error, 'danger');
				return;
			}
			common.notify('日志已清空', 'info');
			return this.refresh();
		}, this));
	},

	handleSave: null,
	handleSaveApply: null,
	handleReset: null
});
