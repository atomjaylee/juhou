const refreshBar = document.querySelector('[data-refresh-scope]');
if (refreshBar) {
  const url = '/refresh?scope=' + encodeURIComponent(refreshBar.dataset.refreshScope);
  const message = refreshBar.querySelector('.refresh-status');
  const countdown = refreshBar.querySelector('.refresh-countdown');
  const button = refreshBar.querySelector('.refresh-button');
  let status, nextAt, canRequestAt, revision, timer, request;
  let submitting = false;

  function render() {
    if (!status) return;
    const remaining = Math.max(0, Math.ceil((nextAt - performance.now()) / 1000));
    const busy = submitting || status.running;
    button.disabled = busy || performance.now() < canRequestAt;
    button.textContent = busy ? '拉取中…' : '立即拉取';
    refreshBar.dataset.refreshState = busy ? 'busy' : status.failed ? 'stale' : 'ready';
    const next = status.next_source ? '下次：' + status.next_source : '下次自动拉取';
    const text = busy ? '正在拉取当前页数据' : (status.failed ? '有来源未完整更新 · ' + next : next);
    countdown.title = text;
    if (message.textContent !== text) message.textContent = text;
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
      const response = await fetch(url, options);
      if (!response.ok) throw Error('Unavailable');
      status = await response.json();
      if (revision === undefined) revision = status.revision;
      if (!status.running && revision !== status.revision) {
        location.reload();
        return;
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
      message.textContent = '暂时无法读取拉取状态';
      countdown.hidden = true;
      button.textContent = '立即拉取';
      button.disabled = false;
      timer = setTimeout(query, 10000);
    }
  }

  button.addEventListener('click', () => {
    submitting = true;
    render();
    void query('POST');
  });
  setInterval(render, 250);
  void query();
}
