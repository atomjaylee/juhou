import {showToast, confirmAction, callMPAPI} from './utils.js';

const rsDialog = document.getElementById('ribbon-studio-modal');
const rsClose = document.getElementById('rs-close');
const rsLibPill = document.getElementById('rs-lib-pill');
const rsToolbar = document.getElementById('rs-toolbar');
const rsFooter = document.getElementById('rs-footer');
const rsFilterTabs = document.getElementById('rs-filter-tabs');
const rsTabUntagged = document.getElementById('rs-tab-untagged');
const rsStats = document.getElementById('rs-stats');
const rsScanAllBtn = document.getElementById('rs-scan-all-btn');
const rsApplyPageBtn = document.getElementById('rs-apply-page-btn');
const rsAutoStampInput = document.getElementById('rs-auto-stamp');
const rsJobBar = document.getElementById('rs-job-bar');
const rsJobText = document.getElementById('rs-job-text');
const rsJobPct = document.getElementById('rs-job-pct');
const rsJobFill = document.getElementById('rs-job-fill');
const rsGrid = document.getElementById('rs-grid');
const rsPageInfo = document.getElementById('rs-page-info');
const rsPrevBtn = document.getElementById('rs-prev-btn');
const rsNextBtn = document.getElementById('rs-next-btn');
const rsToast = document.getElementById('rs-toast');

// Preview view elements
const rsPreviewView = document.getElementById('rs-preview-view');
const rsPreviewTitle = document.getElementById('rs-preview-title');
const rsPreviewStatus = document.getElementById('rs-preview-status');
const rsPreviewFile = document.getElementById('rs-preview-file');
const rsPreviewPrev = document.getElementById('rs-preview-prev');
const rsPreviewNext = document.getElementById('rs-preview-next');
const rsPreviewBack = document.getElementById('rs-preview-back');
const rsPreviewOrig = document.getElementById('rs-preview-orig');
const rsPreviewCanvas = document.getElementById('rs-preview-canvas');
const rsPreviewRestore = document.getElementById('rs-preview-restore');
const rsPreviewConfirm = document.getElementById('rs-preview-confirm');
const rsPreviewFeedback = document.getElementById('rs-preview-feedback');

function setPreviewFeedback(text, kind = '') {
  if (!rsPreviewFeedback) return;
  if (!text) {
    rsPreviewFeedback.hidden = true;
    rsPreviewFeedback.textContent = '';
    rsPreviewFeedback.className = 'rs-preview-feedback';
    return;
  }
  rsPreviewFeedback.textContent = text;
  rsPreviewFeedback.className = `rs-preview-feedback${kind ? ` is-${kind}` : ''}`;
  rsPreviewFeedback.hidden = false;
}

function setJobBar(text, pct, state = '') {
  if (!rsJobBar) return;
  rsJobBar.hidden = false;
  rsJobBar.className = `rs-job-bar${state ? ` is-${state}` : ''}`;
  if (rsJobText) rsJobText.textContent = text;
  if (rsJobPct) rsJobPct.textContent = `${Math.max(0, Math.min(100, Math.round(pct)))}%`;
  if (rsJobFill) rsJobFill.style.width = `${Math.max(0, Math.min(100, Math.round(pct)))}%`;
}

const PAGE_SIZE = 30;
let activeFilter = 'all';
let pageStart = 0;
let totalItems = 0;
let pageItems = [];
let jobPollTimer = null;

let previewItem = null;
let previewKind = '4k';
const imgCache = new Map();

function loadImg(url) {
  if (!url) return Promise.resolve(null);
  if (imgCache.has(url)) return imgCache.get(url);
  const p = new Promise((resolve) => {
    const img = new Image();
    img.crossOrigin = 'anonymous';
    img.onload = () => resolve(img);
    img.onerror = () => resolve(null);
    img.src = url;
  });
  imgCache.set(url, p);
  return p;
}

function getFilteredItems() {
  if (activeFilter === 'untagged') return pageItems.filter((it) => !it.current_ribbon);
  if (activeFilter === 'tagged') return pageItems.filter((it) => Boolean(it.current_ribbon));
  return pageItems;
}

function updateStatsAndPager() {
  const untaggedCount = pageItems.filter((it) => !it.current_ribbon).length;
  if (rsTabUntagged) {
    rsTabUntagged.textContent = untaggedCount > 0 ? `未打标 (${untaggedCount})` : '未打标';
  }
  if (rsStats) {
    rsStats.textContent = `共 ${totalItems} 部`;
  }
  if (rsApplyPageBtn) {
    rsApplyPageBtn.disabled = untaggedCount === 0;
    rsApplyPageBtn.textContent = untaggedCount > 0 ? `打标本页未打标 (${untaggedCount})` : '本页均已打标';
  }
  const pageNum = Math.floor(pageStart / PAGE_SIZE) + 1;
  const totalPages = Math.max(1, Math.ceil(totalItems / PAGE_SIZE));
  if (rsPageInfo) {
    rsPageInfo.textContent = `第 ${pageNum} / ${totalPages} 页（按入库时间倒序）`;
  }
  if (rsPrevBtn) rsPrevBtn.disabled = pageStart <= 0;
  if (rsNextBtn) rsNextBtn.disabled = pageStart + PAGE_SIZE >= totalItems;
}

async function renderPreviewCanvas() {
  if (!rsPreviewCanvas || !previewItem) return;
  const ctx = rsPreviewCanvas.getContext('2d');
  const posterURL = previewItem.full_image_url || previewItem.image_url;
  const barURL = `/api/emby/ribbons/bar/${previewKind}`;

  const [posterImg, barImg] = await Promise.all([loadImg(posterURL), loadImg(barURL)]);
  if (!posterImg || !posterImg.naturalWidth) return;

  const w = posterImg.naturalWidth;
  const h = posterImg.naturalHeight;
  rsPreviewCanvas.width = w;
  rsPreviewCanvas.height = h;

  ctx.clearRect(0, 0, w, h);
  ctx.drawImage(posterImg, 0, 0, w, h);
  if (barImg && barImg.naturalWidth) {
    const barH = Math.max(16, Math.round((w * barImg.naturalHeight) / barImg.naturalWidth));
    ctx.drawImage(barImg, 0, 0, w, barH);
  }
}

function syncPreviewKindButtons() {
  for (const btn of document.querySelectorAll('[data-rs-preview-kind]')) {
    btn.setAttribute('aria-pressed', String(btn.dataset.rsPreviewKind === previewKind));
  }
}

function updatePreviewStatusPill(item) {
  if (!rsPreviewStatus) return;
  if (item.current_ribbon === '4k') {
    rsPreviewStatus.className = 'rs-preview-status rs-badge--4k';
    rsPreviewStatus.textContent = '4K ULTRA HD';
  } else if (item.current_ribbon === 'bluray') {
    rsPreviewStatus.className = 'rs-preview-status rs-badge--bluray';
    rsPreviewStatus.textContent = 'Blu-ray';
  } else {
    rsPreviewStatus.className = 'rs-preview-status rs-badge--none';
    rsPreviewStatus.textContent = '未打标';
  }
}

function syncPreviewNav() {
  const list = getFilteredItems();
  const idx = previewItem ? list.findIndex((it) => it.id === previewItem.id) : -1;
  if (rsPreviewPrev) rsPreviewPrev.disabled = idx <= 0;
  if (rsPreviewNext) rsPreviewNext.disabled = idx < 0 || idx >= list.length - 1;
}

function openPreview(item) {
  previewItem = item;
  previewKind = item._chosenRibbon || item.suggested_ribbon || '4k';
  if (rsPreviewTitle) {
    rsPreviewTitle.textContent = item.year ? `${item.name} (${item.year})` : item.name;
  }
  updatePreviewStatusPill(item);
  if (rsPreviewFile) {
    rsPreviewFile.textContent = item.file_hint || '';
    rsPreviewFile.title = item.file_hint || '';
  }
  if (rsPreviewOrig) {
    rsPreviewOrig.src = item.full_image_url || item.image_url;
  }
  if (rsPreviewRestore) {
    rsPreviewRestore.hidden = !item.has_backup;
  }
  if (rsPreviewConfirm) {
    rsPreviewConfirm.disabled = false;
    rsPreviewConfirm.textContent = '确认上传到 Emby';
  }
  setPreviewFeedback('');
  syncPreviewKindButtons();
  syncPreviewNav();
  if (rsToolbar) rsToolbar.hidden = true;
  if (rsFooter) rsFooter.hidden = true;
  if (rsGrid) rsGrid.hidden = true;
  if (rsPreviewView) rsPreviewView.hidden = false;
  void renderPreviewCanvas();
}

function closePreview() {
  previewItem = null;
  if (rsPreviewView) rsPreviewView.hidden = true;
  if (rsToolbar) rsToolbar.hidden = false;
  if (rsFooter) rsFooter.hidden = false;
  if (rsGrid) rsGrid.hidden = false;
}

function stepPreview(delta) {
  if (!previewItem) return;
  const list = getFilteredItems();
  const idx = list.findIndex((it) => it.id === previewItem.id);
  const next = list[idx + delta];
  if (next) openPreview(next);
}

function renderGrid() {
  if (!rsGrid) return;
  rsGrid.replaceChildren();
  const list = getFilteredItems();
  if (list.length === 0) {
    const empty = document.createElement('p');
    empty.className = 'mp-sites-hint';
    empty.textContent = activeFilter === 'untagged' ? '当前页影片均已打上横标' : '暂无影片';
    rsGrid.append(empty);
    return;
  }

  list.forEach((item, idx) => {
    const card = document.createElement('article');
    card.className = 'rs-card rs-card-clickable';
    card.style.setProperty('--i', String(Math.min(idx, 14)));

    const wrap = document.createElement('div');
    wrap.className = 'rs-poster-wrap';
    wrap.title = item.file_hint || item.name;
    wrap.addEventListener('click', () => openPreview(item));
    const img = document.createElement('img');
    img.src = item.image_url;
    img.alt = item.name;
    img.loading = 'lazy';
    wrap.append(img);

    const badge = document.createElement('span');
    if (item.current_ribbon === '4k') {
      badge.className = 'rs-badge rs-badge--4k';
      badge.textContent = '4K ULTRA HD';
    } else if (item.current_ribbon === 'bluray') {
      badge.className = 'rs-badge rs-badge--bluray';
      badge.textContent = 'Blu-ray';
    } else {
      badge.className = 'rs-badge rs-badge--none';
      badge.textContent = '未打标';
    }
    wrap.append(badge);

    const title = document.createElement('h4');
    title.className = 'rs-title';
    title.textContent = item.year ? `${item.name} (${item.year})` : item.name;
    title.title = item.file_hint ? `${item.name}\n${item.file_hint}` : item.name;
    title.addEventListener('click', () => openPreview(item));

    const actions = document.createElement('div');
    actions.className = 'rs-actions';

    const chosenKind = item._chosenRibbon || item.suggested_ribbon || '4k';
    item._chosenRibbon = chosenKind;

    const seg = document.createElement('div');
    seg.className = 'rs-kind-seg';
    for (const [k, label] of [['4k', '4K'], ['bluray', '蓝光']]) {
      const kb = document.createElement('button');
      kb.type = 'button';
      kb.className = 'rs-kind-btn';
      kb.textContent = label;
      kb.setAttribute('aria-pressed', String(chosenKind === k));
      kb.addEventListener('click', (e) => {
        e.stopPropagation();
        item._chosenRibbon = k;
        renderGrid();
      });
      seg.append(kb);
    }

    const previewBtn = document.createElement('button');
    previewBtn.type = 'button';
    previewBtn.className = item.current_ribbon ? 'rs-mini-btn' : 'rs-mini-btn rs-mini-btn--primary';
    previewBtn.textContent = item.current_ribbon ? '预览' : '预览打标';
    previewBtn.addEventListener('click', (e) => {
      e.stopPropagation();
      openPreview(item);
    });

    actions.append(seg, previewBtn);
    card.append(wrap, title, actions);
    rsGrid.append(card);
  });
}

function renderSkeletonGrid(count = 12) {
  if (!rsGrid) return;
  rsGrid.replaceChildren();
  rsGrid.setAttribute('aria-busy', 'true');
  for (let i = 0; i < count; i++) {
    const card = document.createElement('div');
    card.className = 'rs-card rs-skel-card';
    card.style.setProperty('--skel-i', String(i));
    card.setAttribute('aria-hidden', 'true');

    const poster = document.createElement('div');
    poster.className = 'rs-skel-box rs-skel-poster';
    const title = document.createElement('div');
    title.className = 'rs-skel-box rs-skel-title';
    const actions = document.createElement('div');
    actions.className = 'rs-actions';
    const seg = document.createElement('div');
    seg.className = 'rs-skel-box rs-skel-seg';
    const btn = document.createElement('div');
    btn.className = 'rs-skel-box rs-skel-btn';
    actions.append(seg, btn);

    card.append(poster, title, actions);
    rsGrid.append(card);
  }
}

async function loadPage(start = 0) {
  closePreview();
  pageStart = Math.max(0, start);
  if (rsStats) rsStats.textContent = '正在扫描横标状态…';
  if (rsApplyPageBtn) rsApplyPageBtn.disabled = true;
  if (rsPrevBtn) rsPrevBtn.disabled = true;
  if (rsNextBtn) rsNextBtn.disabled = true;
  renderSkeletonGrid(12);
  try {
    const qs = new URLSearchParams({start: String(pageStart), limit: String(PAGE_SIZE)});
    const resp = await fetch(`/api/emby/ribbons/items?${qs.toString()}`, {cache: 'no-store'});
    const data = await resp.json().catch(() => ({}));
    if (!resp.ok || data.ok === false) throw new Error(data.error || '读取原盘影片失败');
    if (rsLibPill && data.library_name) rsLibPill.textContent = data.library_name;
    totalItems = data.total || 0;
    pageItems = data.items || [];
    rsGrid?.removeAttribute('aria-busy');
    updateStatsAndPager();
    renderGrid();
  } catch (err) {
    pageItems = [];
    rsGrid?.removeAttribute('aria-busy');
    if (rsGrid) {
      rsGrid.replaceChildren();
      const hint = document.createElement('p');
      hint.className = 'mp-sites-hint';
      hint.textContent = err.message || '读取失败';
      rsGrid.append(hint);
    }
    showToast(err.message || '读取原盘影片失败');
  }
}

let wasJobRunning = false;

async function pollJobStatus() {
  try {
    const resp = await fetch('/api/emby/ribbons/job', {cache: 'no-store'});
    const data = await resp.json().catch(() => ({}));
    const job = data.job;
    if (!job) return;
    if (job.running || (job.done_at && Date.now() / 1000 - job.done_at < 60)) {
      const pct = job.total > 0 ? Math.min(100, Math.round((job.scanned / job.total) * 100)) : (job.running ? 5 : 100);
      if (job.running) {
        setJobBar(
          `正在全库扫描 ${job.scanned} / ${job.total || '?'} · 新增打标 ${job.applied} · 跳过已有 ${job.skipped}${job.current ? `（${job.current}）` : ''}`,
          pct,
        );
      } else if (job.error) {
        setJobBar(`✕ 扫描失败：${job.error}`, pct, 'err');
      } else {
        setJobBar(
          `✓ 全库补全完成：共扫描 ${job.scanned} 部 · 新增打标 ${job.applied} 部 · 跳过已有 ${job.skipped} 部${job.failed ? ` · 失败 ${job.failed} 部` : ''}`,
          100,
          'done',
        );
      }
    }
    if (job.running) {
      wasJobRunning = true;
      if (rsScanAllBtn) rsScanAllBtn.disabled = true;
      jobPollTimer = setTimeout(pollJobStatus, 1000);
    } else {
      if (rsScanAllBtn) rsScanAllBtn.disabled = false;
      if (jobPollTimer) {
        clearTimeout(jobPollTimer);
        jobPollTimer = null;
      }
      if (wasJobRunning) {
        wasJobRunning = false;
        if (job.error) {
          showToast(`全库扫描失败：${job.error}`);
        } else {
          showToast(`全库补全完成：新增打标 ${job.applied} 部，跳过 ${job.skipped} 部`);
          if (job.applied > 0) void loadPage(pageStart);
        }
      }
    }
  } catch {
    if (rsScanAllBtn) rsScanAllBtn.disabled = false;
  }
}

async function loadAutoRibbonConfig() {
  if (!rsAutoStampInput) return;
  try {
    const resp = await fetch('/api/emby/ribbons/config', {cache: 'no-store'});
    const data = await resp.json().catch(() => ({}));
    if (resp.ok && data.ok !== false) {
      rsAutoStampInput.checked = Boolean(data.auto_stamp);
    }
  } catch {
    // ignore
  }
}

export async function openRibbonStudio() {
  if (!rsDialog || !rsDialog.showModal) return;
  closePreview();
  rsDialog.showModal();
  document.getElementById('rs-modal-title')?.focus({preventScroll: true});
  void loadAutoRibbonConfig();
  void pollJobStatus();
  await loadPage(0);
}

if (rsDialog) {
  rsClose?.addEventListener('click', () => rsDialog.close());
  rsDialog.addEventListener('click', (e) => {
    if (e.target === rsDialog) rsDialog.close();
  });
  rsDialog.addEventListener('close', () => {
    closePreview();
    if (rsToast) rsToast.hidden = true;
    if (jobPollTimer) {
      clearTimeout(jobPollTimer);
      jobPollTimer = null;
    }
  });

  rsPreviewBack?.addEventListener('click', closePreview);
  rsPreviewPrev?.addEventListener('click', () => stepPreview(-1));
  rsPreviewNext?.addEventListener('click', () => stepPreview(1));

  rsDialog.addEventListener('keydown', (e) => {
    if (!previewItem) return;
    if (e.key === 'ArrowLeft') {
      e.preventDefault();
      stepPreview(-1);
    } else if (e.key === 'ArrowRight') {
      e.preventDefault();
      stepPreview(1);
    } else if (e.key === 'Escape') {
      e.preventDefault();
      closePreview();
    }
  });

  for (const btn of document.querySelectorAll('[data-rs-preview-kind]')) {
    btn.addEventListener('click', () => {
      previewKind = btn.dataset.rsPreviewKind || '4k';
      if (previewItem) previewItem._chosenRibbon = previewKind;
      syncPreviewKindButtons();
      void renderPreviewCanvas();
    });
  }

  rsPreviewConfirm?.addEventListener('click', async () => {
    if (!previewItem) return;
    const item = previewItem;
    const kind = previewKind;
    rsPreviewConfirm.disabled = true;
    rsPreviewConfirm.textContent = '上传中…';
    setPreviewFeedback('正在合成并上传到 Emby…');
    try {
      const res = await callMPAPI('/api/emby/ribbons/apply', {
        items: [{id: item.id, ribbon: kind}],
        force: Boolean(item.current_ribbon),
      });
      const first = (res.results || [])[0];
      if (first?.status === 'applied') {
        item.current_ribbon = kind;
        item._chosenRibbon = kind;
        item.has_backup = true;
        if (first.image_url) {
          item.image_url = first.image_url;
          item.full_image_url = first.image_url.replace('maxWidth=320', 'maxWidth=640');
        }
        if (previewItem === item) {
          if (rsPreviewOrig) rsPreviewOrig.src = item.full_image_url || item.image_url;
          if (rsPreviewRestore) rsPreviewRestore.hidden = false;
          updatePreviewStatusPill(item);
          setPreviewFeedback(`✓ 已上传 ${kind === '4k' ? '4K ULTRA HD' : 'Blu-ray'} 横标`, 'ok');
        }
        showToast(`✓ 已上传「${item.name}」的 ${kind === '4k' ? '4K ULTRA HD' : 'Blu-ray'} 横标`);
        updateStatsAndPager();
        renderGrid();
      } else if (first?.status === 'skipped') {
        setPreviewFeedback('该海报已有横标，已跳过');
        showToast('该海报已有横标，已跳过');
      } else {
        const msg = first?.error || '上传失败';
        setPreviewFeedback(`✕ ${msg}`, 'err');
        showToast(`上传失败：${msg}`);
      }
    } catch (err) {
      const msg = err.message || '上传失败';
      setPreviewFeedback(`✕ ${msg}`, 'err');
      showToast(`上传失败：${msg}`);
    } finally {
      rsPreviewConfirm.disabled = false;
      rsPreviewConfirm.textContent = '确认上传到 Emby';
    }
  });

  rsPreviewRestore?.addEventListener('click', async () => {
    if (!previewItem) return;
    const item = previewItem;
    rsPreviewRestore.disabled = true;
    setPreviewFeedback('正在还原原始海报…');
    try {
      const res = await callMPAPI('/api/emby/ribbons/restore', {id: item.id});
      item.current_ribbon = '';
      if (res.image_url) {
        item.image_url = res.image_url;
        item.full_image_url = res.image_url.replace('maxWidth=320', 'maxWidth=640');
      }
      if (previewItem === item) {
        if (rsPreviewOrig) rsPreviewOrig.src = item.full_image_url || item.image_url;
        updatePreviewStatusPill(item);
        void renderPreviewCanvas();
        setPreviewFeedback('✓ 已还原原始海报', 'ok');
      }
      updateStatsAndPager();
      renderGrid();
      showToast(`✓ 已还原「${item.name}」原始海报`);
    } catch (err) {
      const msg = err.message || '还原失败';
      setPreviewFeedback(`✕ ${msg}`, 'err');
      showToast(`还原失败：${msg}`);
    } finally {
      rsPreviewRestore.disabled = false;
    }
  });

  rsFilterTabs?.addEventListener('click', (e) => {
    const btn = e.target.closest('[data-rs-filter]');
    if (!btn) return;
    activeFilter = btn.dataset.rsFilter || 'all';
    for (const b of rsFilterTabs.querySelectorAll('[data-rs-filter]')) {
      b.setAttribute('aria-selected', String(b === btn));
    }
    closePreview();
    renderGrid();
  });

  rsPrevBtn?.addEventListener('click', () => void loadPage(Math.max(0, pageStart - PAGE_SIZE)));
  rsNextBtn?.addEventListener('click', () => void loadPage(pageStart + PAGE_SIZE));

  rsApplyPageBtn?.addEventListener('click', async () => {
    const targets = pageItems.filter((it) => !it.current_ribbon);
    if (targets.length === 0) return;
    const ok = await confirmAction({
      title: `批量打标本页 ${targets.length} 部未打标原盘？`,
      message: '将自动备份原始海报，并按每部影片当前选定的 4K / 蓝光横标逐一上传到 Emby。',
      confirmText: '确认批量上传',
      danger: false,
    });
    if (!ok) return;
    rsApplyPageBtn.disabled = true;
    let applied = 0;
    let skipped = 0;
    let failed = 0;
    for (let i = 0; i < targets.length; i++) {
      const it = targets[i];
      const kind = it._chosenRibbon || it.suggested_ribbon || '4k';
      rsApplyPageBtn.textContent = `打标中 ${i + 1}/${targets.length}…`;
      setJobBar(`正在打标 ${i + 1} / ${targets.length}（${it.name}）· 成功 ${applied} · 失败 ${failed}`, (i / targets.length) * 100);
      try {
        const res = await callMPAPI('/api/emby/ribbons/apply', {
          items: [{id: it.id, ribbon: kind}],
          force: false,
        });
        const first = (res.results || [])[0];
        if (first?.status === 'applied') {
          applied++;
          it.current_ribbon = kind;
          it.has_backup = true;
          if (first.image_url) {
            it.image_url = first.image_url;
            it.full_image_url = first.image_url.replace('maxWidth=320', 'maxWidth=640');
          }
          renderGrid();
        } else if (first?.status === 'skipped') {
          skipped++;
        } else {
          failed++;
        }
      } catch {
        failed++;
      }
    }
    const summary = `本页打标完成：成功 ${applied} 部${skipped ? ` · 跳过 ${skipped} 部` : ''}${failed ? ` · 失败 ${failed} 部` : ''}`;
    setJobBar(failed > 0 && applied === 0 ? `✕ ${summary}` : `✓ ${summary}`, 100, failed > 0 && applied === 0 ? 'err' : 'done');
    updateStatsAndPager();
    renderGrid();
    showToast(summary);
  });

  rsAutoStampInput?.addEventListener('change', async () => {
    const next = Boolean(rsAutoStampInput.checked);
    rsAutoStampInput.disabled = true;
    try {
      const res = await callMPAPI('/api/emby/ribbons/config', {auto_stamp: next});
      showToast(res.message || (next ? '已开启新片自动打标' : '已关闭新片自动打标'));
    } catch (err) {
      rsAutoStampInput.checked = !next;
      showToast(err.message || '保存自动打标设置失败');
    } finally {
      rsAutoStampInput.disabled = false;
    }
  });

  rsScanAllBtn?.addEventListener('click', async () => {
    const ok = await confirmAction({
      title: '全库扫描补全「原盘」未打标海报？',
      message: '将扫描「原盘」目录全部影片：已有 4K/Blu-ray 横标的自动跳过，仅对未打标原盘自动备份原图并打上对应横标。',
      confirmText: '开始扫描补全',
      danger: false,
    });
    if (!ok) return;
    rsScanAllBtn.disabled = true;
    wasJobRunning = true;
    setJobBar('正在启动全库扫描…', 2);
    try {
      await callMPAPI('/api/emby/ribbons/apply-library', {});
      void pollJobStatus();
    } catch (err) {
      wasJobRunning = false;
      setJobBar(`✕ 启动扫描失败：${err.message || '未知错误'}`, 0, 'err');
      showToast(err.message || '启动扫描失败');
      rsScanAllBtn.disabled = false;
    }
  });
}

document.addEventListener('click', (e) => {
  if (e.target.closest('[data-open-ribbon-studio]')) {
    e.preventDefault();
    void openRibbonStudio();
  }
});
