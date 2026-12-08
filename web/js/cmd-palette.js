import {actions, hasOpenModal, closeAllModals} from './state.js';
import {showToast, buildEmbyPlayURL, buildTVPanURL} from './utils.js';
import {collectCardLogos, workFromCard} from './schedule.js';

// Global Cross-Date Command Palette (⌘K)
const cmdDialog = document.getElementById('cmd-modal');
const cmdInput = document.getElementById('cmd-input');
const cmdResults = document.getElementById('cmd-results');
let cmdTimer;
let cmdTMDBTimer = null;
let cmdController = null;
let cmdRawItems = [];
let cmdItems = [];
let cmdActiveIndex = 0;
let cmdScope = 'all';
let cmdLastQuery = '';
const CMD_HISTORY_KEY = 'juhou.cmd.history';
const cmdFilterBar = document.getElementById('cmd-filter-bar');
const cmdHistoryBar = document.getElementById('cmd-history');
const cmdFootHint = document.getElementById('cmd-foot-hint');

function loadCmdHistory() {
  try {
    const parsed = JSON.parse(localStorage.getItem(CMD_HISTORY_KEY) || '[]');
    return Array.isArray(parsed) ? parsed.filter((s) => typeof s === 'string' && s.trim()) : [];
  } catch {
    return [];
  }
}

function saveCmdHistoryQuery(raw) {
  const q = (raw || '').trim();
  if (!q || q.length < 2) return;
  try {
    const next = [q, ...loadCmdHistory().filter((x) => x.toLowerCase() !== q.toLowerCase())].slice(0, 6);
    localStorage.setItem(CMD_HISTORY_KEY, JSON.stringify(next));
  } catch {
    // Ignore storage errors.
  }
}

function renderCmdHistory() {
  if (!cmdHistoryBar) return;
  const q = (cmdInput?.value || '').trim();
  const list = loadCmdHistory();
  if (q || list.length === 0) {
    cmdHistoryBar.hidden = true;
    return;
  }
  cmdHistoryBar.hidden = false;
  cmdHistoryBar.replaceChildren();
  const lbl = document.createElement('span');
  lbl.className = 'cmd-history-label';
  lbl.textContent = '最近';
  cmdHistoryBar.append(lbl);
  for (const term of list) {
    const chip = document.createElement('button');
    chip.type = 'button';
    chip.className = 'cmd-history-chip';
    chip.textContent = term;
    chip.addEventListener('click', () => {
      if (!cmdInput) return;
      cmdInput.value = term;
      cmdInput.focus();
      renderCmdHistory();
      void fetchCmdSearch(term, false);
    });
    cmdHistoryBar.append(chip);
  }
  const clearBtn = document.createElement('button');
  clearBtn.type = 'button';
  clearBtn.className = 'cmd-history-clear';
  clearBtn.textContent = '清空';
  clearBtn.addEventListener('click', () => {
    try { localStorage.removeItem(CMD_HISTORY_KEY); } catch {}
    renderCmdHistory();
  });
  cmdHistoryBar.append(clearBtn);
}

function buildCmdWork(sr) {
  const matchedCard = sr.key ? document.querySelector(`.card[data-key="${CSS.escape(sr.key)}"]`) : null;
  const logos = collectCardLogos(matchedCard);
  if (!logos.length) {
    for (const mark of sr.platform_logos || []) {
      const image = document.createElement('img');
      image.src = mark.logo;
      image.alt = image.title = mark.name;
      logos.push(image);
    }
  }
  const work = {
    key: sr.key || '',
    tmdbId: Number(sr.tmdb_id || 0),
    kind: sr.kind || 'drama',
    title: sr.title || '',
    season: sr.season ? String(sr.season) : '',
    episodes: sr.episodes || '',
    totalEp: Number(sr.total_ep || 0),
    releaseNote: sr.release_note || '',
    rating: sr.rating || '',
    year: sr.year || '',
    genres: sr.genres || '',
    overview: sr.overview || '',
    cast: sr.cast_details || (sr.cast || []).map((name) => ({name})),
    schedule: sr.schedule || '',
    seasonDetail: sr.season_detail || '',
    watchedEp: Number(sr.watched_ep || 0),
    airedMax: Number(sr.aired_max || 0),
    region: sr.region || '',
    platforms: sr.platforms || '',
    state: sr.state || '',
    source: '',
    page: sr.page || '',
    tmdb: sr.tmdb || '',
    panSearchHref: sr.pan_search_href || '',
    poster: sr.poster || sr.thumb || '',
    info: sr.info || '',
    date: sr.date || '',
    followed: Boolean(sr.followed),
    mpSubscribed: Boolean(sr.mp_subscribed),
    mpSubId: Number(sr.mp_sub_id || 0),
    mpState: sr.mp_state || '',
    mpTotalEp: Number(sr.mp_total_ep || 0),
    mpLackEp: Number(sr.mp_lack_ep || 0),
    mpDownloadedEp: Number(sr.mp_downloaded_ep || 0),
    mpAiredLack: Number(sr.mp_aired_lack || 0),
    mpBestVersion: Boolean(sr.mp_best_version),
    mpQuality: sr.mp_quality || '',
    doubanTotalEp: Number(sr.douban_total_ep || 0),
    effectiveTotalEp: Math.max(Number(sr.total_ep || 0), Number(sr.mp_total_ep || 0), Number(sr.douban_total_ep || 0)),
    embyInLibrary: Boolean(sr.emby_in_library),
    embyItemId: sr.emby_item_id || '',
    embyEpCount: Number(sr.emby_ep_count || 0),
    embyAiredLack: Number(sr.emby_aired_lack || 0),
    embyRemaining: Number(sr.emby_remaining || 0),
    embyResolution: sr.emby_resolution || '',
    embyHasZhSub: Boolean(sr.emby_has_zh_sub),
    logos,
  };
  return {work, matchedCard};
}

function appendHighlightedText(parent, text, query) {
  const raw = String(text || '');
  const cleanQ = (query || '').trim().replace(/\s+(?:19|20)\d{2}$/, '').trim();
  if (!cleanQ || cleanQ.length < 1 || /^https?:|^tmdb:/i.test(cleanQ)) {
    parent.append(document.createTextNode(raw));
    return;
  }
  const lowerRaw = raw.toLowerCase();
  const lowerQ = cleanQ.toLowerCase();
  const pos = lowerRaw.indexOf(lowerQ);
  if (pos === -1) {
    parent.append(document.createTextNode(raw));
    return;
  }
  if (pos > 0) parent.append(document.createTextNode(raw.slice(0, pos)));
  const mark = document.createElement('mark');
  mark.className = 'cmd-hl';
  mark.textContent = raw.slice(pos, pos + cleanQ.length);
  parent.append(mark);
  if (pos + cleanQ.length < raw.length) {
    parent.append(document.createTextNode(raw.slice(pos + cleanQ.length)));
  }
}

function getCmdPanHref(item) {
  if (item.pan_search_href) return item.pan_search_href;
  if (Number(item.tmdb_id) > 0) {
    return item.kind === 'movie'
      ? `https://re0.me/tmdb/movie/${Number(item.tmdb_id)}`
      : `https://re0.me/tmdb/tv/${Number(item.tmdb_id)}`;
  }
  if (item.title) return 'https://re0.me/search?keyword=' + encodeURIComponent(item.title);
  return '';
}

function renderCmdResults(rawItems, preserveKey = '') {
  if (!cmdResults) return;
  cmdRawItems = rawItems || [];
  const q = (cmdInput?.value || '').trim();
  const mpConfigured = document.querySelector('main.page-main')?.dataset.mpConfigured === '1';

  const filtered = cmdRawItems.filter((item) => {
    if (cmdScope === 'movie') return item.kind === 'movie';
    if (cmdScope === 'drama') return item.kind === 'drama';
    if (cmdScope === 'person') return item.kind === 'person';
    if (cmdScope === 'emby') return Boolean(item.emby_in_library || item.source === 'emby');
    return true;
  });

  const groups = [];
  if (q) {
    const personGroup = filtered.filter((it) => it.kind === 'person');
    const embyGroup = filtered.filter((it) => it.kind !== 'person' && (it.emby_in_library || it.source === 'emby'));
    const schedGroup = filtered.filter((it) => it.kind !== 'person' && !it.emby_in_library && it.source !== 'emby' && it.source !== 'tmdb');
    const tmdbGroup = filtered.filter((it) => it.kind !== 'person' && !it.emby_in_library && it.source === 'tmdb');
    if (embyGroup.length) groups.push({label: `Emby 已入库 (${embyGroup.length})`, items: embyGroup});
    if (personGroup.length) groups.push({label: `演员 / 影人 (${personGroup.length})`, items: personGroup});
    if (schedGroup.length) groups.push({label: `近期排期 (${schedGroup.length})`, items: schedGroup});
    if (tmdbGroup.length) groups.push({label: `TMDB 全库 (${tmdbGroup.length})`, items: tmdbGroup});
  } else if (filtered.length) {
    groups.push({label: '', items: filtered});
  }

  const flatItems = [];
  for (const g of groups) {
    for (const it of g.items) flatItems.push(it);
  }
  if (q) {
    flatItems.push({
      _fallback: true,
      key: '__fallback__',
      title: q,
      pan_search_href: 'https://re0.me/search?keyword=' + encodeURIComponent(q),
    });
  }

  cmdItems = flatItems;
  let nextActive = 0;
  if (preserveKey) {
    const keptIdx = cmdItems.findIndex((it) => it.key === preserveKey);
    if (keptIdx >= 0) nextActive = keptIdx;
  }
  cmdActiveIndex = Math.max(0, Math.min(cmdItems.length - 1, nextActive));

  cmdResults.replaceChildren();
  if (cmdItems.length === 0) {
    const empty = document.createElement('li');
    empty.className = 'cmd-empty';
    empty.textContent = '没有找到匹配的剧集或电影';
    cmdResults.append(empty);
    return;
  }

  let runningIdx = 0;
  const renderItemRow = (item) => {
    const idx = runningIdx++;
    const isActive = idx === cmdActiveIndex;
    const li = document.createElement('li');
    li.className = 'cmd-item' + (isActive ? ' is-active' : '') + (item._fallback ? ' is-fallback' : '');
    li.setAttribute('role', 'option');
    li.setAttribute('aria-selected', String(isActive));

    if (item._fallback) {
      const icon = document.createElement('span');
      icon.className = 'cmd-fallback-icon';
      icon.dataset.actionLogo = 're0';
      const info = document.createElement('div');
      info.className = 'cmd-info';
      const titleEl = document.createElement('div');
      titleEl.className = 'cmd-title';
      titleEl.textContent = `直接去 re0.me 搜索「${item.title}」`;
      const metaEl = document.createElement('div');
      metaEl.className = 'cmd-meta';
      metaEl.textContent = '未命中或想查更多网盘资源时，新标签页直接打开 re0 搜索';
      info.append(titleEl, metaEl);
      li.append(icon, info);
    } else if (item.kind === 'person') {
      const posterWrap = document.createElement('div');
      posterWrap.className = 'cmd-poster is-person';
      if (item.thumb || item.poster) {
        const img = document.createElement('img');
        img.src = item.thumb || item.poster;
        img.alt = '';
        posterWrap.append(img);
      } else {
        posterWrap.textContent = [...(item.title || '')][0] || '演';
      }

      const info = document.createElement('div');
      info.className = 'cmd-info';
      const titleEl = document.createElement('div');
      titleEl.className = 'cmd-title';
      appendHighlightedText(titleEl, item.title, q);
      const metaEl = document.createElement('div');
      metaEl.className = 'cmd-meta';
      metaEl.textContent = [item.region || '演员', item.info].filter(Boolean).join(' · ');
      info.append(titleEl, metaEl);

      const rowActions = document.createElement('div');
      rowActions.className = 'cmd-row-actions';
      const openChip = document.createElement('span');
      openChip.className = 'cmd-act-btn';
      openChip.textContent = '作品';
      rowActions.append(openChip);

      li.append(posterWrap, info, rowActions);
    } else {
      const posterWrap = document.createElement('div');
      posterWrap.className = 'cmd-poster';
      if (item.thumb || item.poster) {
        const img = document.createElement('img');
        img.src = item.thumb || item.poster;
        img.alt = '';
        posterWrap.append(img);
      }

      const info = document.createElement('div');
      info.className = 'cmd-info';
      const titleEl = document.createElement('div');
      titleEl.className = 'cmd-title';
      if (item.followed) titleEl.append(document.createTextNode('★ '));
      appendHighlightedText(titleEl, item.title, q);
      const metaEl = document.createElement('div');
      metaEl.className = 'cmd-meta';
      metaEl.textContent = [
        item.region,
        item.year,
        item.platforms,
        item.season ? `第 ${item.season} 季` : '',
        item.emby_ep_count ? `Emby ${item.emby_ep_count} 集` : '',
        item.rating ? `TMDB ${item.rating}` : '',
      ].filter(Boolean).join(' · ');
      info.append(titleEl, metaEl);

      const rowActions = document.createElement('div');
      rowActions.className = 'cmd-row-actions';

      const embyPlayURL = item.emby_item_id ? buildEmbyPlayURL(item.emby_item_id) : '';
      if (embyPlayURL) {
        const embyLink = document.createElement('a');
        embyLink.className = 'cmd-act-btn is-emby';
        embyLink.dataset.actionLogo = 'emby';
        embyLink.href = embyPlayURL;
        embyLink.target = '_blank';
        embyLink.rel = 'noopener';
        embyLink.textContent = '播放';
        embyLink.setAttribute('aria-label', '去 Emby 播放');
        embyLink.addEventListener('click', (e) => {
          e.stopPropagation();
          saveCmdHistoryQuery(q || item.title);
        });
        rowActions.append(embyLink);
      }

      const panHref = getCmdPanHref(item);
      if (panHref) {
        const panLink = document.createElement('a');
        panLink.className = 'cmd-act-btn is-pan';
        panLink.href = panHref;
        panLink.target = '_blank';
        panLink.rel = 'noopener';
        panLink.textContent = '搜盘';
        panLink.setAttribute('aria-label', '搜网盘');
        panLink.addEventListener('click', (e) => {
          e.stopPropagation();
          saveCmdHistoryQuery(q || item.title);
        });
        rowActions.append(panLink);
      }

      if (mpConfigured && !item.mp_subscribed && Number(item.tmdb_id) > 0) {
        const subBtn = document.createElement('button');
        subBtn.type = 'button';
        subBtn.className = 'cmd-act-btn is-sub';
        subBtn.dataset.actionLogo = 'moviepilot';
        subBtn.textContent = '订阅';
        subBtn.setAttribute('aria-label', '添加 MoviePilot 订阅');
        subBtn.addEventListener('click', (e) => {
          e.stopPropagation();
          saveCmdHistoryQuery(q || item.title);
          cmdDialog?.close();
          const {work, matchedCard} = buildCmdWork(item);
          actions.openMPPreSubModal(work, matchedCard);
        });
        rowActions.append(subBtn);
      }

      li.append(posterWrap, info, rowActions);
    }

    li.addEventListener('mouseenter', () => setCmdActive(idx));
    li.addEventListener('click', () => selectCmdItem(idx));
    cmdResults.append(li);
  };

  for (const g of groups) {
    if (g.label) {
      const header = document.createElement('li');
      header.className = 'cmd-group-label';
      header.setAttribute('aria-hidden', 'true');
      header.textContent = g.label;
      cmdResults.append(header);
    }
    for (const it of g.items) {
      renderItemRow(it);
    }
  }
  if (q) {
    renderItemRow(cmdItems[cmdItems.length - 1]);
  }
}

function setCmdActive(idx) {
  if (!cmdResults || cmdItems.length === 0) return;
  cmdActiveIndex = Math.max(0, Math.min(cmdItems.length - 1, idx));
  const rows = Array.from(cmdResults.querySelectorAll('.cmd-item'));
  rows.forEach((row, i) => {
    const active = i === cmdActiveIndex;
    row.classList.toggle('is-active', active);
    row.setAttribute('aria-selected', String(active));
    if (active) row.scrollIntoView({block: 'nearest'});
  });
}

function selectCmdItem(idx, opts = {}) {
  const sr = cmdItems[idx];
  if (!sr) return;
  const q = (cmdInput?.value || '').trim();
  saveCmdHistoryQuery(q || sr.title);
  if (sr._fallback) {
    cmdDialog?.close();
    window.open(sr.pan_search_href, '_blank', 'noopener');
    return;
  }
  if (opts.openPan) {
    const panHref = getCmdPanHref(sr);
    if (panHref) {
      cmdDialog?.close();
      window.open(panHref, '_blank', 'noopener');
      return;
    }
  }
  if (opts.openEmby && sr.emby_item_id) {
    const playURL = buildEmbyPlayURL(sr.emby_item_id);
    if (playURL) {
      cmdDialog?.close();
      window.open(playURL, '_blank', 'noopener');
      return;
    }
  }
  cmdDialog?.close();
  openSearchWork(sr);
}

function openSearchWork(sr) {
  if (sr.kind === 'person' && Number(sr.tmdb_id) > 0) {
    const back = new URL(location.href);
    back.searchParams.delete('work');
    const from = encodeURIComponent(back.pathname + back.search);
    actions.openActorModal(`/actors/${Number(sr.tmdb_id)}?from=${from}`);
    return;
  }
  const {work, matchedCard} = buildCmdWork(sr);
  if (work.mpSubscribed) {
    void actions.openMPModalWithWork(work, matchedCard);
  } else {
    actions.openModalWithWork(work, matchedCard);
  }
}

export async function openLinkedWork() {
  const current = location.href;
  const params = new URLSearchParams(location.search);
  const work = params.get('work') || '';
  const match = /^(movie|tv):([1-9]\d{0,9})$/.exec(work);
  if (!match) return;
  const [, medium, id] = match;
  const season = Number(params.get('season'));
  const episode = Number(params.get('episode'));
  const linkedEpisode = medium === 'tv' && Number.isSafeInteger(season) && season > 0 &&
    Number.isSafeInteger(episode) && episode > 0;
  try {
    const response = await fetch(`/search?tmdb=1&q=${encodeURIComponent('tmdb:' + work)}`);
    if (!response.ok) throw new Error('search unavailable');
    const data = await response.json();
    if (location.href !== current || hasOpenModal()) return;
    const matches = data.results?.filter((item) => item.tmdb_id === Number(id) &&
      item.kind === (medium === 'movie' ? 'movie' : 'drama')) || [];
    const result = (linkedEpisode && matches.find((item) => item.season === season)) || matches[0];
    if (result) {
      if (linkedEpisode && actions.openWorkEpisodeSearch(buildCmdWork(result).work, season, episode)) return;
      openSearchWork(result);
    } else {
      showToast('暂时找不到这部作品');
    }
  } catch {
    if (location.href === current) showToast('暂时无法打开作品详情');
  }
}

function isDirectTMDBQuery(q) {
  return /themoviedb\.org\/(movie|tv)\/\d+/i.test(q) || /^tmdb:(?:(movie|tv):)?\d+$/i.test(q);
}

async function fetchCmdSearch(q, includeTMDB = false) {
  cmdController?.abort();
  const controller = cmdController = new AbortController();
  const direct = isDirectTMDBQuery(q);
  const shouldTMDB = includeTMDB || direct;
  const prevSelectedKey = (q === cmdLastQuery && cmdItems[cmdActiveIndex]) ? cmdItems[cmdActiveIndex].key : '';
  cmdLastQuery = q;
  try {
    const url = '/search?q=' + encodeURIComponent(q) + (shouldTMDB ? '&tmdb=1' : '');
    const resp = await fetch(url, {signal: controller.signal});
    if (!resp.ok) return;
    const data = await resp.json();
    if (controller.signal.aborted) return;
    renderCmdResults(data.results || [], shouldTMDB ? prevSelectedKey : '');
    if (cmdFootHint) {
      if (!q) {
        cmdFootHint.textContent = '↑↓ 选择 · Enter 详情 · ⌘↵ 直跳 re0 搜网盘 · 粘贴 TMDB 链接直达';
      } else if (shouldTMDB) {
        cmdFootHint.textContent = '已搜索排期' + (data.emby_enabled ? ' · Emby 片库' : '') + (data.tmdb_enabled ? ' · TMDB 在线' : '') + ' · ⌘↵ 直跳 re0';
      } else if (data.tmdb_enabled && q.length >= 2) {
        cmdFootHint.textContent = '正在补充 TMDB 在线结果… · ⌘↵ 直跳 re0';
      } else {
        cmdFootHint.textContent = '↑↓ 选择 · Enter 详情 · ⌘↵ 直跳 re0 · Esc 关闭';
      }
    }
    if (!shouldTMDB && data.tmdb_enabled && q.length >= 2) {
      clearTimeout(cmdTMDBTimer);
      cmdTMDBTimer = setTimeout(() => {
        cmdTMDBTimer = null;
        if (cmdDialog?.open && cmdInput?.value.trim() === q) {
          void fetchCmdSearch(q, true);
        }
      }, 240);
    }
  } catch {
    // Ignore abort or transient offline error.
  }
}


export function openCmdPalette() {
  if (!cmdDialog || !cmdDialog.showModal) return;
  closeAllModals({excludeCmd: true});
  clearTimeout(cmdTMDBTimer);
  cmdInput.value = '';
  cmdScope = 'all';
  if (cmdFilterBar) {
    for (const p of cmdFilterBar.querySelectorAll('[data-cmd-scope]')) {
      p.setAttribute('aria-pressed', String(p.dataset.cmdScope === 'all'));
    }
  }
  cmdDialog.showModal();
  cmdInput.focus();
  renderCmdHistory();
  void fetchCmdSearch('', false);
}

document.addEventListener('click', (e) => {
  if (e.target.closest('[data-open-cmd]')) {
    e.preventDefault();
    openCmdPalette();
  }
});

if (cmdFilterBar) {
  cmdFilterBar.addEventListener('click', (e) => {
    const pill = e.target.closest('[data-cmd-scope]');
    if (!pill) return;
    cmdScope = pill.dataset.cmdScope || 'all';
    for (const p of cmdFilterBar.querySelectorAll('[data-cmd-scope]')) {
      p.setAttribute('aria-pressed', String(p === pill));
    }
    renderCmdResults(cmdRawItems);
    cmdInput?.focus();
  });
}

if (cmdDialog) {
  cmdDialog.addEventListener('click', (e) => {
    if (e.target === cmdDialog) cmdDialog.close();
  });
  cmdInput?.addEventListener('input', () => {
    clearTimeout(cmdTimer);
    clearTimeout(cmdTMDBTimer);
    renderCmdHistory();
    const q = cmdInput.value.trim();
    const delay = isDirectTMDBQuery(q) ? 10 : 60;
    cmdTimer = setTimeout(() => {
      cmdTimer = null;
      void fetchCmdSearch(q, false);
    }, delay);
  });
  cmdInput?.addEventListener('keydown', async (e) => {
    if (e.key === 'ArrowDown') {
      e.preventDefault();
      setCmdActive(cmdActiveIndex + 1);
    } else if (e.key === 'ArrowUp') {
      e.preventDefault();
      setCmdActive(cmdActiveIndex - 1);
    } else if (e.key === 'Enter') {
      e.preventDefault();
      if (cmdTimer) {
        clearTimeout(cmdTimer);
        cmdTimer = null;
        await fetchCmdSearch(cmdInput.value.trim(), false);
      }
      selectCmdItem(cmdActiveIndex, {
        openPan: e.metaKey || e.ctrlKey,
        openEmby: e.shiftKey,
      });
    }
  });
}
