import {state, actions} from './state.js';
import {
  showToast,
  callMPAPI,
  MP_RESOLUTION_OPTIONS,
  MP_QUALITY_OPTIONS,
  MP_EFFECT_OPTIONS,
  formatTorrentBytes,
} from './utils.js';
import {syncCardBadges} from './schedule.js';
import {
  getMPSitesCache,
  saveSelectedMPSites,
  defaultMPSearchSites,
  renderMPSitesChips,
  loadMPSites,
} from './mp-sites.js';
import {extractTorrentQualities} from './mp-ep-search.js';

const mpPreSubDialog = document.getElementById('mp-presub-modal');
const mpPreSubPoster = document.getElementById('mp-presub-poster');
const mpPreSubTitle = document.getElementById('mp-presub-title');
const mpPreSubSub = document.getElementById('mp-presub-sub');
const mpPreSubClose = document.getElementById('mp-presub-close');
const mpPreSubSitesList = document.getElementById('mp-presub-sites-list');
const mpPreSubSearchGo = document.getElementById('mp-presub-search-go');
const mpPreSubExactGo = document.getElementById('mp-presub-exact-go');
const mpPreSubSearchProgress = document.getElementById('mp-presub-search-progress');
const mpPreSubSearchResults = document.getElementById('mp-presub-search-results');
const mpPreSubForm = document.getElementById('mp-presub-form');
const mpPreSubCancel = document.getElementById('mp-presub-cancel');
const mpPreSubSubmit = document.getElementById('mp-presub-submit');
const mpPreSubToast = document.getElementById('mp-presub-toast');
let mpPreSubState = null;
let mpPreSubSearchController = null;
const dialog = document.getElementById('detail-modal');

function renderMPPreSubSitesBar() {
  renderMPSitesChips(mpPreSubSitesList, mpPreSubState?.selectedSites || [], (next) => {
    if (!mpPreSubState) return;
    mpPreSubState.selectedSites = next;
    saveSelectedMPSites(next);
    renderMPPreSubSitesBar();
  });
}

function renderMPPreSubSearchMessage(kind, text) {
  if (!mpPreSubSearchResults) return;
  mpPreSubSearchResults.replaceChildren();
  const box = document.createElement('div');
  box.className = 'mp-presub-state ' + kind;
  box.textContent = text;
  if (kind === 'is-loading') {
    const skel = document.createElement('div');
    skel.className = 'mp-search-skeleton';
    skel.setAttribute('aria-hidden', 'true');
    skel.innerHTML = '<span></span><span></span>';
    mpPreSubSearchResults.append(box, skel);
    return box;
  }
  mpPreSubSearchResults.append(box);
  return box;
}

function applyTorrentSpecsToPreSub(item) {
  const applied = [];
  const resSel = document.getElementById('mp-presub-res');
  const qualSel = document.getElementById('mp-presub-qual');
  const effSel = document.getElementById('mp-presub-eff');
  const hay = `${item.resolution || ''} ${item.title || ''} ${item.description || ''}`.toUpperCase();
  const pickOption = (sel, candidates) => {
    if (!sel) return '';
    const opts = Array.from(sel.options);
    for (const cand of candidates) {
      const match = opts.find((o) => o.value && (o.value.toUpperCase() === cand.toUpperCase() || o.value.toUpperCase().includes(cand.toUpperCase())));
      if (match) {
        sel.value = match.value;
        return match.label || match.value;
      }
    }
    return '';
  };
  const resCandidates = [];
  if (item.resolution) resCandidates.push(item.resolution);
  if (/2160P|4K/i.test(hay)) resCandidates.push('2160p', '4k');
  else if (/1080P/i.test(hay)) resCandidates.push('1080p');
  else if (/720P/i.test(hay)) resCandidates.push('720p');
  const pickedRes = pickOption(resSel, resCandidates);
  if (pickedRes) applied.push(pickedRes);

  const qualCandidates = extractTorrentQualities(item);
  if (/REMUX/i.test(hay)) qualCandidates.push('REMUX');
  if (/BLURAY|BLU-RAY/i.test(hay)) qualCandidates.push('BluRay');
  if (/WEB-DL|WEBDL/i.test(hay)) qualCandidates.push('WEB-DL');
  if (/WEBRIP/i.test(hay)) qualCandidates.push('WEBRip');
  const pickedQual = pickOption(qualSel, qualCandidates);
  if (pickedQual) applied.push(pickedQual);

  const effCandidates = [];
  if (/DOVI|DOLBY\s*VISION|\bDV\b/i.test(hay)) effCandidates.push('Dolby Vision', 'DoVi', 'DV');
  if (/HDR10\+/i.test(hay)) effCandidates.push('HDR10+');
  else if (/HDR/i.test(hay)) effCandidates.push('HDR');
  const pickedEff = pickOption(effSel, effCandidates);
  if (pickedEff) applied.push(pickedEff);

  if (applied.length > 0) {
    showToast(`已套用参考规格：${applied.join(' · ')}`);
  } else {
    showToast('该种子未识别出可套用的规格，可手动选择上方规则');
  }
}

function renderMPPreSubSearchResults(hits) {
  if (!mpPreSubSearchResults) return;
  if (!Array.isArray(hits) || hits.length === 0) {
    renderMPPreSubSearchMessage('is-empty', '未在所选站点检索到参考资源（新剧首播前通常无种，可直接按偏好设置上方规则）。');
    return;
  }
  if (!mpPreSubState) return;
  mpPreSubState.hits = hits;
  mpPreSubState.resFilter = '';
  mpPreSubState.keyword = '';
  mpPreSubState.sort = 'seeders';
  mpPreSubState.limit = 12;

  const getResBucket = (item) => {
    const r = (item.resolution || '').toLowerCase();
    if (r) return r;
    const hay = `${item.title || ''} ${item.description || ''}`;
    if (/2160p|4k/i.test(hay)) return '2160p';
    if (/1080p/i.test(hay)) return '1080p';
    if (/720p/i.test(hay)) return '720p';
    return '其他';
  };

  mpPreSubSearchResults.replaceChildren();

  const toolbar = document.createElement('div');
  toolbar.className = 'mp-presub-toolbar';

  const pillsWrap = document.createElement('div');
  pillsWrap.className = 'mp-presub-res-pills';

  const toolsRight = document.createElement('div');
  toolsRight.className = 'mp-presub-tools-right';

  const kwInput = document.createElement('input');
  kwInput.type = 'search';
  kwInput.className = 'mp-presub-filter-input';
  kwInput.placeholder = '筛词/站点/字幕组…';
  kwInput.autocomplete = 'off';

  const sortSel = document.createElement('select');
  sortSel.className = 'mp-presub-sort-select';
  sortSel.setAttribute('aria-label', '排序方式');
  for (const [val, label] of [
    ['seeders', '做种最多'],
    ['size_desc', '体积最大'],
    ['size_asc', '体积最小'],
    ['default', '默认顺序'],
  ]) {
    const opt = document.createElement('option');
    opt.value = val;
    opt.textContent = label;
    sortSel.append(opt);
  }
  sortSel.value = mpPreSubState.sort;

  const countEl = document.createElement('span');
  countEl.className = 'mp-presub-count';

  toolsRight.append(kwInput, sortSel, countEl);
  toolbar.append(pillsWrap, toolsRight);

  const scrollBox = document.createElement('div');
  scrollBox.className = 'mp-presub-torrent-scroll';

  const renderList = () => {
    if (!mpPreSubState) return;
    const rf = mpPreSubState.resFilter;
    const kw = mpPreSubState.keyword.trim().toLowerCase();
    const sortBy = mpPreSubState.sort;

    let filtered = mpPreSubState.hits.filter((item) => {
      if (rf && getResBucket(item) !== rf) return false;
      if (kw) {
        const hay = `${item.title || ''} ${item.description || ''} ${item.site_name || ''}`.toLowerCase();
        if (!hay.includes(kw)) return false;
      }
      return true;
    });

    if (sortBy === 'seeders') {
      filtered = [...filtered].sort((a, b) => (Number(b.seeders) || 0) - (Number(a.seeders) || 0));
    } else if (sortBy === 'size_desc') {
      filtered = [...filtered].sort((a, b) => (Number(b.size_bytes) || 0) - (Number(a.size_bytes) || 0));
    } else if (sortBy === 'size_asc') {
      filtered = [...filtered].sort((a, b) => (Number(a.size_bytes) || 0) - (Number(b.size_bytes) || 0));
    }

    const shown = filtered.slice(0, mpPreSubState.limit);
    countEl.textContent = filtered.length === mpPreSubState.hits.length
      ? `${filtered.length} 条`
      : `${filtered.length}/${mpPreSubState.hits.length}`;

    scrollBox.replaceChildren();
    if (shown.length === 0) {
      const empty = document.createElement('div');
      empty.className = 'mp-presub-state is-empty';
      empty.textContent = '没有符合当前筛选条件的种子';
      scrollBox.append(empty);
      return;
    }

    for (const item of shown) {
      const row = document.createElement('div');
      row.className = 'mp-presub-torrent-row';

      const main = document.createElement('div');
      main.className = 'mp-presub-torrent-main';

      const titleEl = document.createElement('div');
      titleEl.className = 'mp-presub-torrent-title';
      titleEl.textContent = item.title || '未命名种子';
      titleEl.title = [item.title, item.description].filter(Boolean).join('\n');

      const sub = document.createElement('div');
      sub.className = 'mp-presub-torrent-sub';
      if (item.site_name) {
        const sTag = document.createElement('span');
        sTag.className = 'mp-torrent-tag is-site';
        sTag.textContent = item.site_name;
        sub.append(sTag);
      }
      if (item.resolution) {
        const rTag = document.createElement('span');
        rTag.className = 'mp-torrent-tag';
        rTag.textContent = item.resolution;
        sub.append(rTag);
      }
      for (const q of extractTorrentQualities(item).slice(0, 2)) {
        const qTag = document.createElement('span');
        qTag.className = 'mp-torrent-tag';
        qTag.textContent = q;
        sub.append(qTag);
      }
      if (item.free) {
        const fTag = document.createElement('span');
        fTag.className = 'mp-torrent-tag is-free';
        fTag.textContent = '免费';
        sub.append(fTag);
      }
      for (const note of item.notes || []) {
        const nTag = document.createElement('span');
        nTag.className = 'mp-torrent-tag is-doubt';
        nTag.textContent = note;
        sub.append(nTag);
      }
      const stat = document.createElement('span');
      stat.className = 'mp-presub-torrent-stat';
      const parts = [];
      const sizeStr = formatTorrentBytes(item.size_bytes);
      if (sizeStr) parts.push(sizeStr);
      parts.push(`↑${item.seeders ?? 0}`);
      stat.textContent = parts.join(' · ');
      sub.append(stat);

      main.append(titleEl, sub);

      const applyBtn = document.createElement('button');
      applyBtn.type = 'button';
      applyBtn.className = 'btn btn--sm mp-presub-apply-btn';
      applyBtn.textContent = '套用';
      applyBtn.title = '自动填入该种子的画质与规格到上方规则';
      applyBtn.addEventListener('click', () => applyTorrentSpecsToPreSub(item));

      row.append(main, applyBtn);
      scrollBox.append(row);
    }

    const remaining = filtered.length - shown.length;
    if (remaining > 0) {
      const moreBtn = document.createElement('button');
      moreBtn.type = 'button';
      moreBtn.className = 'mp-presub-more-btn';
      moreBtn.textContent = `展开 ${remaining} 条`;
      moreBtn.addEventListener('click', () => {
        mpPreSubState.limit += 25;
        renderList();
      });
      scrollBox.append(moreBtn);
    }
  };

  const renderResPills = () => {
    const resCounts = new Map();
    for (const hit of hits) {
      const bucket = getResBucket(hit);
      resCounts.set(bucket, (resCounts.get(bucket) || 0) + 1);
    }
    const resOrder = ['2160p', '4k', '1080p', '720p', '其他'];
    const sortedRes = Array.from(resCounts.entries()).sort((a, b) => {
      const ia = resOrder.indexOf(a[0]);
      const ib = resOrder.indexOf(b[0]);
      if (ia !== -1 && ib !== -1) return ia - ib;
      if (ia !== -1) return -1;
      if (ib !== -1) return 1;
      return b[1] - a[1];
    });
    pillsWrap.replaceChildren();
    const addPill = (val, label) => {
      const btn = document.createElement('button');
      btn.type = 'button';
      btn.className = 'mp-filter-chip';
      btn.textContent = label;
      btn.setAttribute('aria-pressed', String(mpPreSubState.resFilter === val));
      btn.addEventListener('click', () => {
        mpPreSubState.resFilter = val;
        mpPreSubState.limit = 12;
        renderResPills();
        renderList();
      });
      pillsWrap.append(btn);
    };
    addPill('', `全部 ${hits.length}`);
    for (const [res, cnt] of sortedRes) {
      addPill(res, `${res} ${cnt}`);
    }
  };

  kwInput.addEventListener('input', () => {
    mpPreSubState.keyword = kwInput.value;
    mpPreSubState.limit = 12;
    renderList();
  });
  sortSel.addEventListener('change', () => {
    mpPreSubState.sort = sortSel.value;
    mpPreSubState.limit = 12;
    renderList();
  });

  renderResPills();
  renderList();
  mpPreSubSearchResults.append(toolbar, scrollBox);
  return () => {
    const scrollTop = scrollBox.scrollTop;
    renderResPills();
    renderList();
    scrollBox.scrollTop = scrollTop;
  };
}

function setMPPreSubSearchProgress(text) {
  if (!mpPreSubSearchProgress) return;
  mpPreSubSearchProgress.textContent = text;
  mpPreSubSearchProgress.hidden = !text;
}

function setMPPreSubSearching(mode) {
  if (mpPreSubSearchGo) {
    mpPreSubSearchGo.disabled = Boolean(mode);
    mpPreSubSearchGo.textContent = mode === 'quick' ? '检索中…' : '检索';
  }
  if (mpPreSubExactGo) {
    mpPreSubExactGo.disabled = Boolean(mode);
    mpPreSubExactGo.textContent = mode === 'exact' ? '精确检索中…' : '精确再搜';
  }
}

// Exact results are confirmed by MoviePilot, so they clear the doubts on a match already listed.
function mergePreSubHits(hits, incoming) {
  const keyOf = (item) => item.page_url || [item.site_name, item.title, item.size_bytes].join('|');
  const known = new Map(hits.map((item) => [keyOf(item), item]));
  let added = 0;
  for (const item of incoming) {
    const same = known.get(keyOf(item));
    if (same) {
      if (!item.notes?.length) delete same.notes;
      continue;
    }
    known.set(keyOf(item), item);
    hits.push(item);
    added++;
  }
  return added;
}

async function runMPPreSubSearch({exact = false} = {}) {
  if (!mpPreSubState) return;
  const {work, selectedSites: chosenSites} = mpPreSubState;
  if (chosenSites.length === 0) {
    setMPPreSubSearchProgress('');
    renderMPPreSubSearchMessage('is-error', `请先勾选 1～${MP_MAX_SEARCH_SITES} 个站点再检索。`);
    return;
  }
  mpPreSubSearchController?.abort();
  const controller = mpPreSubSearchController = new AbortController();
  setMPPreSubSearching(exact ? 'exact' : 'quick');
  const searchState = mpPreSubState;
  const siteKey = [...chosenSites].sort((a, b) => a - b).join(',');
  // An exact search takes a while, so it adds to the results already on screen.
  const previous = exact && searchState.search?.siteKey === siteKey ? searchState.search : null;
  const search = searchState.search = previous || {siteKey, hits: [], refresh: null};
  const {hits} = search;
  if (hits.length) {
    setMPPreSubSearchProgress('正在精确检索，可能需要几十秒；现有结果可先使用');
  } else {
    setMPPreSubSearchProgress('');
    renderMPPreSubSearchMessage('is-loading', exact
      ? `正在从 ${chosenSites.length} 个站点精确检索，可能需要几十秒…`
      : `正在从 ${chosenSites.length} 个站点检索参考资源…`);
  }
  let reader;
  let completed = 0;
  let failed = 0;
  let timedOut = 0;
  let partial = 0;
  let added = 0;
  const problems = () => [
    failed > timedOut ? `${failed - timedOut} 站失败` : '',
    timedOut ? `${timedOut} 站超时` : '',
    partial ? `${partial} 站结果未取全` : '',
  ].filter(Boolean).map((text) => ` · ${text}`).join('');
  try {
    const resp = await fetch('/api/mp/subscribe/preview-search', {
      method: 'POST',
      headers: {'Content-Type': 'application/json', 'X-Juhou-Action': '1'},
      body: JSON.stringify({
        tmdbid: Number(work.tmdbId || 0),
        title: work.title || '',
        year: Number(work.year) || 0,
        movie: work.kind === 'movie',
        season: Number(work.season || 0),
        sites: chosenSites,
        exact,
      }),
      signal: controller.signal,
    });
    if (!resp.ok || !resp.body) {
      const data = await resp.json().catch(() => ({}));
      throw new Error(data.error || '检索失败');
    }
    reader = resp.body.getReader();
    const decoder = new TextDecoder();
    let pending = '';
    for (;;) {
      const {value, done} = await reader.read();
      if (controller.signal.aborted) return;
      pending += decoder.decode(value, {stream: !done});
      const lines = pending.split('\n');
      pending = lines.pop();
      for (const line of lines) {
        if (!line.trim()) continue;
        const batch = JSON.parse(line);
        completed++;
        if (batch.failed) failed++;
        if (batch.timed_out) timedOut++;
        if (batch.partial) partial++;
        if (batch.results?.length) {
          added += mergePreSubHits(hits, batch.results);
          if (search.refresh) search.refresh();
          else search.refresh = renderMPPreSubSearchResults(hits);
        }
        setMPPreSubSearchProgress(`${exact ? '精确检索' : '已检索'} ${completed}/${chosenSites.length} 站${problems()}`);
      }
      if (done) break;
    }
    if (completed !== chosenSites.length) throw new Error('检索连接中断，请重试');
    if (!hits.length) {
      if (failed === completed) {
        renderMPPreSubSearchMessage('is-error', timedOut === failed
          ? '所选站点检索超时，请稍后重试。'
          : '所选站点暂时无法返回结果，请稍后重试。');
      } else {
        renderMPPreSubSearchMessage('is-empty', exact
          ? '本次精确检索未搜到参考资源，可稍后重试，也可以直接订阅。'
          : '本次未搜到参考资源，可重试或点「精确再搜」，也可以直接订阅。');
      }
    }
    if (exact && hits.length && failed < completed) {
      setMPPreSubSearchProgress(`精确检索完成，${added ? `新增 ${added} 条` : '没有新增资源'}${problems()}`);
    } else if (!problems()) {
      setMPPreSubSearchProgress('');
    }
  } catch (err) {
    if (controller.signal.aborted) return;
    const message = err.message || '检索失败';
    if (hits.length) setMPPreSubSearchProgress(message);
    else {
      setMPPreSubSearchProgress('');
      renderMPPreSubSearchMessage('is-error', message);
    }
  } finally {
    if (reader) void reader.cancel().catch(() => {});
    if (!controller.signal.aborted) setMPPreSubSearching('');
  }
}

function renderMPPreSubForm() {
  if (!mpPreSubForm || !mpPreSubState) return;
  mpPreSubForm.replaceChildren();
  const makeField = (label, id, value, type = 'text', placeholder = '') => {
    const wrap = document.createElement('label');
    wrap.className = 'mp-field';
    const s = document.createElement('span');
    s.textContent = label;
    const inp = document.createElement('input');
    inp.type = type;
    inp.id = id;
    inp.value = value ?? '';
    if (placeholder) inp.placeholder = placeholder;
    wrap.append(s, inp);
    return wrap;
  };
  const makeSelectField = (label, id, options) => {
    const wrap = document.createElement('label');
    wrap.className = 'mp-field';
    const s = document.createElement('span');
    s.textContent = label;
    const sel = document.createElement('select');
    sel.className = 'mp-select';
    sel.id = id;
    for (const opt of options) {
      const optionEl = document.createElement('option');
      optionEl.value = opt.value;
      optionEl.textContent = opt.label;
      sel.append(optionEl);
    }
    wrap.append(s, sel);
    return wrap;
  };
  const coreGrid = document.createElement('div');
  coreGrid.className = 'mp-presub-core-grid';
  coreGrid.append(
    makeSelectField('分辨率', 'mp-presub-res', MP_RESOLUTION_OPTIONS),
    makeSelectField('质量', 'mp-presub-qual', MP_QUALITY_OPTIONS),
    makeSelectField('视频特效', 'mp-presub-eff', MP_EFFECT_OPTIONS),
  );

  const ruleBar = document.createElement('div');
  ruleBar.className = 'mp-presub-rule-bar';

  const bestLabel = document.createElement('label');
  bestLabel.className = 'mp-check-field';
  const bestCheck = document.createElement('input');
  bestCheck.type = 'checkbox';
  bestCheck.id = 'mp-presub-best';
  const bestText = document.createElement('span');
  bestText.textContent = '开启洗版（自动升级更高规格）';
  bestLabel.append(bestCheck, bestText);

  const advToggle = document.createElement('button');
  advToggle.type = 'button';
  advToggle.className = 'mp-presub-adv-toggle';
  advToggle.textContent = '高级规则 ▾';
  advToggle.setAttribute('aria-expanded', 'false');

  const advGrid = document.createElement('div');
  advGrid.className = 'mp-presub-adv-grid';
  advGrid.hidden = true;
  advGrid.append(
    makeField('保存路径', 'mp-presub-path', '', 'text', '系统默认'),
    makeField('包含词', 'mp-presub-inc', '', 'text', '正则或 | 分隔'),
    makeField('排除词', 'mp-presub-exc', '', 'text', '正则或 | 分隔'),
  );

  advToggle.addEventListener('click', () => {
    advGrid.hidden = !advGrid.hidden;
    advToggle.textContent = advGrid.hidden ? '高级规则 ▾' : '高级规则 ▴';
    advToggle.setAttribute('aria-expanded', String(!advGrid.hidden));
  });

  ruleBar.append(bestLabel, advToggle);
  mpPreSubForm.append(coreGrid, ruleBar, advGrid);
}

export function openMPPreSubModal(work, card) {
  if (!mpPreSubDialog || !mpPreSubDialog.showModal) return;
  mpPreSubSearchController?.abort();
  const isMovie = work.kind === 'movie';
  const sitesCached = Array.isArray(getMPSitesCache());
  const state = {
    work,
    card,
    selectedSites: defaultMPSearchSites(),
  };
  mpPreSubState = state;
  if (mpPreSubPoster) {
    mpPreSubPoster.replaceChildren();
    if (work.poster) {
      const img = document.createElement('img');
      img.src = work.poster;
      img.alt = '';
      mpPreSubPoster.append(img);
    } else {
      const ph = document.createElement('span');
      ph.className = 'placeholder';
      ph.textContent = work.title || '';
      mpPreSubPoster.append(ph);
    }
  }
  if (mpPreSubTitle) mpPreSubTitle.textContent = work.title || '新增订阅';
  if (mpPreSubSub) {
    mpPreSubSub.replaceChildren();
    const addChip = (text, cls = '') => {
      if (!text) return;
      const s = document.createElement('span');
      s.className = 'mp-meta-chip' + (cls ? ' ' + cls : '');
      s.textContent = text;
      mpPreSubSub.append(s);
    };
    addChip(isMovie ? '电影' : `第 ${work.season || 1} 季`);
    const yr = work.year || (work.date ? work.date.slice(0, 4) : '');
    if (yr) addChip(yr);
    if (work.rating) addChip(`★ ${work.rating}`, 'is-rating');
  }
  setMPPreSubSearching('');
  setMPPreSubSearchProgress('');
  renderMPPreSubSitesBar();
  renderMPPreSubForm();
  renderMPPreSubSearchMessage('is-empty', '勾选 1～5 个站点后点击「检索」，可预览种子并一键套用画质规格。');
  if (mpPreSubSubmit) {
    mpPreSubSubmit.disabled = false;
    mpPreSubSubmit.textContent = '订阅';
  }
  mpPreSubDialog.showModal();
  mpPreSubTitle?.focus({preventScroll: true});
  if (!sitesCached) {
    void loadMPSites().then(() => {
      if (mpPreSubState !== state || !mpPreSubDialog.open) return;
      state.selectedSites = defaultMPSearchSites();
      renderMPPreSubSitesBar();
    });
  }
}

async function submitMPPreSub() {
  if (!mpPreSubState) return;
  const {work, card} = mpPreSubState;
  if (mpPreSubSubmit) {
    mpPreSubSubmit.disabled = true;
    mpPreSubSubmit.textContent = '订阅中…';
  }
  try {
    const data = await callMPAPI('/api/mp/subscribe', {
      tmdbid: work.tmdbId,
      name: work.title,
      year: work.year || (work.date ? work.date.slice(0, 4) : ''),
      kind: work.kind,
      season: work.season ? Number(work.season) : 0,
      resolution: document.getElementById('mp-presub-res')?.value.trim() || '',
      quality: document.getElementById('mp-presub-qual')?.value.trim() || '',
      effect: document.getElementById('mp-presub-eff')?.value.trim() || '',
      save_path: document.getElementById('mp-presub-path')?.value.trim() || '',
      include: document.getElementById('mp-presub-inc')?.value.trim() || '',
      exclude: document.getElementById('mp-presub-exc')?.value.trim() || '',
      best_version: Boolean(document.getElementById('mp-presub-best')?.checked),
    });
    const sub = data.subscription;
    work.mpSubscribed = true;
    work.followed = true;
    work.mpSubId = sub?.id || work.mpSubId || 0;
    work.mpState = '订阅中';
    work.mpTotalEp = sub?.total_episode || work.totalEp || 0;
    work.mpLackEp = sub?.lack_episode ?? work.mpTotalEp;
    work.mpDownloadedEp = Math.max(0, work.mpTotalEp - work.mpLackEp);
    work.mpAiredLack = (!work.kind || work.kind === 'drama') && work.airedMax > work.mpDownloadedEp
      ? Math.max(0, work.airedMax - work.mpDownloadedEp)
      : 0;
    syncCardBadges(card, {
      followed: true,
      mpSubscribed: true,
      mpSubId: work.mpSubId,
      mpState: work.mpState,
      mpTotal: work.mpTotalEp,
      mpLack: work.mpLackEp,
      mpDownloaded: work.mpDownloadedEp,
      mpAiredLack: work.mpAiredLack,
      mpBest: Boolean(sub?.best_version),
    });
    state.syncFollowToggle();
    state.applyFilter();
    mpPreSubDialog.close();
    dialog.close();
    showToast(data.message || `已加入 MoviePilot 订阅：${work.title}`);
    if (work.mpSubId > 0) {
      void actions.openMPModalWithWork(work, card);
    }
  } catch (err) {
    showToast(err.message || '订阅失败');
  } finally {
    if (mpPreSubSubmit) {
      mpPreSubSubmit.disabled = false;
      mpPreSubSubmit.textContent = '订阅';
    }
  }
}

if (mpPreSubDialog) {
  mpPreSubClose?.addEventListener('click', () => mpPreSubDialog.close());
  mpPreSubCancel?.addEventListener('click', () => mpPreSubDialog.close());
  mpPreSubDialog.addEventListener('click', (e) => {
    if (e.target === mpPreSubDialog) mpPreSubDialog.close();
  });
  mpPreSubDialog.addEventListener('close', () => {
    mpPreSubSearchController?.abort();
    if (mpPreSubToast) mpPreSubToast.hidden = true;
  });
  mpPreSubSearchGo?.addEventListener('click', () => {
    void runMPPreSubSearch();
  });
  mpPreSubExactGo?.addEventListener('click', () => {
    void runMPPreSubSearch({exact: true});
  });
  mpPreSubSitesList?.addEventListener('keydown', (e) => {
    if (e.key === 'Enter' && e.target.closest('.mp-filter-chip')) {
      e.preventDefault();
      void runMPPreSubSearch();
    }
  });
  mpPreSubSubmit?.addEventListener('click', () => {
    void submitMPPreSub();
  });
}

