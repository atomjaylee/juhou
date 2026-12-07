const refreshBar = document.querySelector('[data-refresh-scope]');
if (refreshBar) {
  let scope = refreshBar.dataset.refreshScope;
  const pill = refreshBar.querySelector('.refresh-pill');
  const message = refreshBar.querySelector('.refresh-status');
  const countdown = refreshBar.querySelector('.refresh-countdown');
  const button = refreshBar.querySelector('.refresh-button');
  const popover = refreshBar.querySelector('#status-popover');
  const popoverSummary = popover?.querySelector('.popover-summary');
  const popoverList = popover?.querySelector('.popover-list');
  let status, nextAt, canRequestAt, revision, timer, request;
  let submitting = false;

  const statusLabels = {
    ok: '正常',
    partial: '部分更新',
    stale: '待更新',
    pending: '等待中',
    disabled: '未启用',
    unavailable: '不可用',
  };

  function refreshURL() {
    return '/refresh?scope=' + encodeURIComponent(scope);
  }

  function formatTime(iso) {
    if (!iso) return '未核对';
    const d = new Date(iso);
    if (Number.isNaN(d.getTime())) return '未核对';
    return d.toLocaleTimeString('zh-CN', {hour: '2-digit', minute: '2-digit', hour12: false});
  }

  async function loadPopoverDetails() {
    if (!popoverList || !popoverSummary) return;
    popoverSummary.textContent = '正在核查…';
    try {
      const resp = await fetch('/readyz', {cache: 'no-store'});
      const data = await resp.json();
      const page = (data.pages || []).find((p) => p.name === scope);
      if (!page) {
        popoverSummary.textContent = '暂无明细';
        return;
      }
      const okCount = page.sources.filter((s) => s.status === 'ok').length;
      popoverSummary.textContent = `${okCount}/${page.sources.length} 项正常`;
      popoverList.replaceChildren();
      for (const src of page.sources) {
        const li = document.createElement('li');
        const left = document.createElement('span');
        left.className = 'popover-src';
        const dot = document.createElement('span');
        dot.className = 'dot';
        dot.style.background = src.status === 'ok' ? '#2F7D4E' : src.status === 'partial' || src.status === 'stale' ? '#C87D1E' : '#87867F';
        let displayName = src.name;
        if (src.id && src.id.endsWith('-episodes')) {
          displayName = `${src.name}（正片核对）`;
        } else if (['iqiyi', 'youku', 'tencent', 'mango', 'youku-movie'].includes(src.id)) {
          displayName = `${src.name}（待播）`;
        }
        left.append(dot, document.createTextNode(displayName));

        const right = document.createElement('span');
        right.className = 'popover-meta';
        const stateText = statusLabels[src.status] || src.status;
        right.textContent = src.last_snapshot_at ? `${stateText} · ${src.items} 条 · ${formatTime(src.last_snapshot_at)}` : stateText;
        li.append(left, right);
        popoverList.append(li);
      }
    } catch {
      popoverSummary.textContent = '暂无法读取状态';
    }
  }

  function setPopoverOpen(open) {
    if (!popover || !pill) return;
    popover.hidden = !open;
    pill.setAttribute('aria-expanded', String(open));
    if (open) void loadPopoverDetails();
  }

  pill?.addEventListener('click', (e) => {
    e.stopPropagation();
    setPopoverOpen(popover.hidden);
  });

  document.addEventListener('click', (e) => {
    if (popover && !popover.hidden && !refreshBar.contains(e.target)) {
      setPopoverOpen(false);
    }
  });

  document.addEventListener('keydown', (e) => {
    if (e.key === 'Escape' && popover && !popover.hidden) {
      setPopoverOpen(false);
    }
  });

  function render() {
    if (!status) return;
    const now = performance.now();
    const remaining = Math.max(0, Math.ceil((nextAt - now) / 1000));
    const coolSecs = Math.max(0, Math.ceil((canRequestAt - now) / 1000));
    const busy = submitting || status.running;
    button.disabled = busy || coolSecs > 0;
    button.textContent = busy ? '刷新中…' : '刷新';
    button.title = busy ? '正在刷新排期…' : coolSecs > 0 ? `冷却中，${coolSecs} 秒后可再次手动刷新` : '立即手动刷新排期';
    refreshBar.dataset.refreshState = busy ? 'busy' : status.failed ? 'stale' : 'ready';
    const shortLabel = busy ? '排期更新中' : status.failed ? '排期部分待更' : '排期正常';
    if (message.textContent !== shortLabel) message.textContent = shortLabel;
    const nextHint = status.next_source ? `下次自动拉取排期：${status.next_source}` : '点击查看各平台排期抓取状态';
    if (pill) pill.title = status.failed ? `部分来源暂未更新 · ${nextHint}` : nextHint;
    countdown.hidden = busy;
    countdown.textContent = `${Math.floor(remaining / 60)}:${String(remaining % 60).padStart(2, '0')}`;
  }

  async function query(method = 'GET') {
    clearTimeout(timer);
    request?.abort();
    const controller = request = new AbortController();
    const options = {method, signal: controller.signal};
    if (method === 'POST') options.headers = {'X-Juhou-Refresh': '1'};
    try {
      const response = await fetch(refreshURL(), options);
      if (!response.ok) throw Error('Unavailable');
      status = await response.json();
      if (revision === undefined) revision = status.revision;
      if (!status.running && revision !== status.revision) {
        revision = status.revision;
        if (typeof window.juhouNavigate === 'function') {
          void window.juhouNavigate(location.href, false);
        } else {
          location.reload();
          return;
        }
      }
      nextAt = performance.now() + status.next_seconds * 1000;
      canRequestAt = performance.now() + status.wait_seconds * 1000;
      submitting = false;
      render();
      timer = setTimeout(query, status.running ? 1200 : Math.min(15000, Math.max(1000, status.next_seconds * 1000)));
    } catch {
      if (controller.signal.aborted) return;
      submitting = false;
      status = undefined;
      refreshBar.dataset.refreshState = 'unavailable';
      message.textContent = '连接异常';
      countdown.hidden = true;
      button.textContent = '刷新';
      button.disabled = false;
      timer = setTimeout(query, 10000);
    }
  }

  window.setRefreshScope = (nextScope) => {
    if (!nextScope || nextScope === scope) return;
    scope = nextScope;
    refreshBar.dataset.refreshScope = scope;
    revision = undefined;
    status = undefined;
    setPopoverOpen(false);
    void query();
  };

  button.addEventListener('click', () => {
    submitting = true;
    render();
    void query('POST');
  });
  setInterval(render, 250);
  void query();
}
