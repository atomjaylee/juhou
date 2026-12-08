import {actions} from './state.js';
import {showToast, confirmAction, callMPAPI, isEmbyConfigured, isMPConfigured} from './utils.js';

const colDialog = document.getElementById('collection-modal');
const colHeroBackdrop = document.getElementById('col-hero-backdrop');
const colHeroPoster = document.getElementById('col-hero-poster');
const colModalTitle = document.getElementById('col-modal-title');
const colHeroYears = document.getElementById('col-hero-years');
const colHeroOverview = document.getElementById('col-hero-overview');
const colHeroStats = document.getElementById('col-hero-stats');
const colModalClose = document.getElementById('col-modal-close');
const colMissingSwitch = document.getElementById('col-missing-switch');
const colMissingOnly = document.getElementById('col-missing-only');
const colSortSelect = document.getElementById('col-sort-select');
const colSubMissingBtn = document.getElementById('col-sub-missing-btn');
const colPartsGrid = document.getElementById('col-parts-grid');
const colEmpty = document.getElementById('col-empty');
const colModalToast = document.getElementById('col-modal-toast');

const modalCollectionBanner = document.getElementById('modal-collection-banner');
const detailDialog = document.getElementById('detail-modal');

const LISTS_SNAP_PREFIX = 'juhou_lists_snap_v2_';
const LISTS_SNAP_MAX_AGE_MS = 24 * 60 * 60 * 1000;

function readListsSnap(key) {
  try {
    const raw = localStorage.getItem(LISTS_SNAP_PREFIX + key);
    if (!raw) return null;
    const parsed = JSON.parse(raw);
    if (!parsed || !parsed.data || Date.now() - Number(parsed.at || 0) > LISTS_SNAP_MAX_AGE_MS) {
      return null;
    }
    return parsed.data;
  } catch {
    return null;
  }
}

function writeListsSnap(key, data) {
  try {
    localStorage.setItem(LISTS_SNAP_PREFIX + key, JSON.stringify({at: Date.now(), data}));
  } catch {
    // ignore storage quota errors
  }
}

const listsCache = {
  collections: null,
  douban: null,
  tmdb_top: null,
};

let activeCollection = null;
let colController = null;
let bannerController = null;
let listsSearchTimer = null;
let listsSearchController = null;

function createCheckSvg() {
  const ns = 'http://www.w3.org/2000/svg';
  const svg = document.createElementNS(ns, 'svg');
  svg.setAttribute('viewBox', '0 0 16 16');
  svg.setAttribute('width', '13');
  svg.setAttribute('height', '13');
  svg.setAttribute('aria-hidden', 'true');
  const path = document.createElementNS(ns, 'path');
  path.setAttribute('d', 'm4.2 8.2 2.4 2.4 5.2-5.3');
  path.setAttribute('fill', 'none');
  path.setAttribute('stroke', 'currentColor');
  path.setAttribute('stroke-width', '2');
  path.setAttribute('stroke-linecap', 'round');
  path.setAttribute('stroke-linejoin', 'round');
  svg.append(path);
  return svg;
}

function listMovieToWork(item) {
  return {
    key: `movie:tmdb:${item.tmdb_id}`,
    tmdbId: Number(item.tmdb_id || 0),
    kind: 'movie',
    title: item.title || '',
    season: '',
    episodes: '',
    totalEp: 0,
    releaseNote: item.release_date || item.year || '',
    rating: item.rating || '',
    year: item.year || '',
    genres: item.douban_rating ? `豆瓣 ${item.douban_rating}` : '',
    overview: item.overview || item.quote || '',
    cast: [],
    schedule: '',
    seasonDetail: '',
    watchedEp: 0,
    airedMax: 0,
    region: item.douban_rating ? '豆瓣经典' : 'TMDB 电影',
    platforms: '',
    state: item.emby_in_library ? 'Emby 已入库' : '',
    source: 'lists',
    page: item.tmdb_url || '',
    tmdb: item.tmdb_url || '',
    poster: item.poster || item.thumb || '',
    info: item.quote || (item.release_date ? `上映日期：${item.release_date}` : ''),
    date: item.release_date || '',
    followed: Boolean(item.mp_subscribed),
    mpSubscribed: Boolean(item.mp_subscribed),
    mpSubId: Number(item.mp_sub_id || 0),
    mpState: item.mp_state || '',
    mpTotalEp: 0,
    mpLackEp: item.emby_in_library ? 0 : 1,
    mpDownloadedEp: item.emby_in_library ? 1 : 0,
    mpAiredLack: 0,
    mpBestVersion: Boolean(item.mp_best),
    mpQuality: '',
    doubanTotalEp: 0,
    effectiveTotalEp: 0,
    embyInLibrary: Boolean(item.emby_in_library),
    embyItemId: item.emby_item_id || '',
    embyEpCount: 0,
    embyAiredLack: 0,
    embyRemaining: 0,
    embyResolution: item.emby_res || '',
    embyHasZhSub: Boolean(item.emby_zh),
    logos: [],
  };
}

function openListMovie(item) {
  const work = listMovieToWork(item);
  if (work.mpSubscribed && work.mpSubId > 0) {
    void actions.openMPModalWithWork(work, null);
  } else {
    actions.openModalWithWork(work, null);
  }
}

function renderCollectionParts() {
  if (!colPartsGrid || !activeCollection) return;
  colPartsGrid.replaceChildren();
  const missingOnly = Boolean(colMissingOnly?.checked);
  const sortBy = colSortSelect?.value || 'date_asc';

  let parts = [...(activeCollection.parts || [])];
  if (missingOnly) {
    parts = parts.filter((p) => !p.emby_in_library);
  }
  if (sortBy === 'date_desc') {
    parts.sort((a, b) => (b.release_date || '').localeCompare(a.release_date || ''));
  } else if (sortBy === 'rating_desc') {
    parts.sort((a, b) => Number(b.rating || 0) - Number(a.rating || 0));
  } else {
    parts.sort((a, b) => {
      if (!a.release_date && !b.release_date) return a.rank - b.rank;
      if (!a.release_date) return 1;
      if (!b.release_date) return -1;
      return a.release_date.localeCompare(b.release_date);
    });
  }

  if (colEmpty) colEmpty.hidden = parts.length > 0;
  parts.forEach((part, idx) => {
    const card = document.createElement('article');
    card.className = 'col-part-card' + (part.emby_in_library ? ' is-inlib' : '');
    card.style.setProperty('--i', String(idx));
    card.tabIndex = 0;
    card.setAttribute('role', 'button');
    card.setAttribute('aria-label', `${part.title}${part.release_date ? '，' + part.release_date : ''}`);

    const posterWrap = document.createElement('div');
    posterWrap.className = 'col-part-poster';
    if (part.thumb || part.poster) {
      const img = document.createElement('img');
      img.src = part.thumb || part.poster;
      img.alt = '';
      img.loading = 'lazy';
      img.decoding = 'async';
      posterWrap.append(img);
    }
    const idxBadge = document.createElement('span');
    idxBadge.className = 'col-part-index';
    idxBadge.textContent = String(part.rank || 0).padStart(2, '0');
    posterWrap.append(idxBadge);

    if (part.emby_in_library) {
      const dot = document.createElement('span');
      dot.className = 'chart-emby-dot';
      dot.title = part.emby_res ? `Emby 已入库 · ${part.emby_res}` : 'Emby 已入库';
      dot.append(createCheckSvg());
      posterWrap.append(dot);
    } else if (part.mp_subscribed) {
      const mpPill = document.createElement('span');
      mpPill.className = 'chart-mp-pill';
      mpPill.textContent = '订阅中';
      posterWrap.append(mpPill);
    }

    if (part.rating) {
      const score = document.createElement('span');
      score.className = 'chart-score-pill';
      score.textContent = `★ ${part.rating}`;
      posterWrap.append(score);
    }

    if (part.pan_href) {
      const hoverBar = document.createElement('div');
      hoverBar.className = 'poster-hover-bar';
      const panLink = document.createElement('a');
      panLink.className = 'poster-hover-pan';
      panLink.href = part.pan_href;
      panLink.target = '_blank';
      panLink.rel = 'noopener';
      panLink.textContent = '搜盘';
      panLink.title = `去 re0 搜网盘《${part.title}》`;
      panLink.addEventListener('click', (e) => e.stopPropagation());
      hoverBar.append(panLink);
      posterWrap.append(hoverBar);
    }

    const info = document.createElement('div');
    const title = document.createElement('h3');
    title.className = 'col-part-title';
    title.textContent = part.title;
    title.title = part.title;
    const date = document.createElement('p');
    date.className = 'col-part-date';
    date.textContent = part.release_date || part.year || '待定';
    info.append(title, date);

    card.append(posterWrap, info);
    const open = () => {
      colDialog?.close();
      openListMovie(part);
    };
    card.addEventListener('click', open);
    card.addEventListener('keydown', (e) => {
      if (e.key === 'Enter' || e.key === ' ') {
        e.preventDefault();
        open();
      }
    });
    colPartsGrid.append(card);
  });
}

function renderCollectionHeroStats() {
  if (!colHeroStats || !activeCollection) return;
  colHeroStats.replaceChildren();
  const total = activeCollection.total_count || 0;
  const emby = activeCollection.emby_count || 0;
  const mp = activeCollection.mp_count || 0;
  const missingUnsub = (activeCollection.parts || []).filter((p) => !p.emby_in_library && !p.mp_subscribed).length;

  const totalChip = document.createElement('span');
  totalChip.className = 'col-stat-chip';
  totalChip.textContent = `共 ${total} 部`;
  colHeroStats.append(totalChip);

  if (activeCollection.emby_configured) {
    const embyChip = document.createElement('span');
    embyChip.className = 'col-stat-chip' + (total > 0 && emby >= total ? ' is-ok' : '');
    embyChip.textContent = total > 0 && emby >= total ? `Emby 已收齐 (${emby}/${total})` : `Emby 已收 ${emby} / ${total}`;
    colHeroStats.append(embyChip);
  }
  if (mp > 0) {
    const mpChip = document.createElement('span');
    mpChip.className = 'col-stat-chip is-mp';
    mpChip.textContent = `订阅中 ${mp}`;
    colHeroStats.append(mpChip);
  }
  if (colMissingSwitch) {
    colMissingSwitch.hidden = !activeCollection.emby_configured;
  }
  if (colSubMissingBtn) {
    const canBatchSub = Boolean(activeCollection.mp_configured && missingUnsub > 0);
    colSubMissingBtn.hidden = !canBatchSub;
    if (canBatchSub) {
      colSubMissingBtn.textContent = `一键订阅缺失 (${missingUnsub})`;
      colSubMissingBtn.disabled = false;
    }
  }
}

export async function openCollectionModal(collectionId, preview = null) {
  if (!colDialog || !colDialog.showModal || !(Number(collectionId) > 0)) return;
  colController?.abort();
  const controller = colController = new AbortController();

  activeCollection = null;
  if (colMissingOnly) colMissingOnly.checked = false;
  if (colSortSelect) colSortSelect.value = 'date_asc';
  if (colModalTitle) colModalTitle.textContent = preview?.name || '正在加载系列…';
  if (colHeroYears) {
    colHeroYears.textContent = preview?.year_range || '';
    colHeroYears.hidden = !preview?.year_range;
  }
  if (colHeroOverview) {
    colHeroOverview.textContent = preview?.overview || '';
    colHeroOverview.hidden = !preview?.overview;
  }
  if (colHeroBackdrop) {
    colHeroBackdrop.style.backgroundImage = preview?.backdrop ? `url("${preview.backdrop}")` : '';
  }
  if (colHeroPoster) {
    colHeroPoster.replaceChildren();
    if (preview?.poster) {
      const img = document.createElement('img');
      img.src = preview.poster;
      img.alt = '';
      colHeroPoster.append(img);
    }
  }
  if (colHeroStats) colHeroStats.replaceChildren();
  if (colSubMissingBtn) colSubMissingBtn.hidden = true;
  if (colEmpty) colEmpty.hidden = true;
  if (colPartsGrid) {
    colPartsGrid.replaceChildren();
    for (let i = 0; i < 6; i++) {
      const sk = document.createElement('div');
      sk.className = 'lists-skeleton-card is-poster';
      sk.style.setProperty('--sk-i', String(i));
      sk.innerHTML = '<div class="sk-box sk-poster-art"></div><div class="sk-lines"><span class="sk-box sk-title"></span><span class="sk-box sk-meta"></span></div>';
      colPartsGrid.append(sk);
    }
  }

  colDialog.showModal();
  colModalTitle?.focus({preventScroll: true});

  try {
    const resp = await fetch(`/api/lists/collection/${encodeURIComponent(collectionId)}`, {
      signal: controller.signal,
      cache: 'no-store',
    });
    const data = await resp.json().catch(() => ({}));
    if (controller.signal.aborted) return;
    if (!resp.ok || data.ok === false) {
      throw new Error(data.error || '加载系列详情失败');
    }
    activeCollection = data;
    if (colModalTitle) colModalTitle.textContent = data.name || '系列详情';
    if (colHeroYears) {
      colHeroYears.textContent = data.year_range || '';
      colHeroYears.hidden = !data.year_range;
    }
    if (colHeroOverview) {
      colHeroOverview.textContent = data.overview || '';
      colHeroOverview.hidden = !data.overview;
    }
    if (colHeroBackdrop) {
      const bg = data.backdrop || data.poster || '';
      colHeroBackdrop.style.backgroundImage = bg ? `url("${bg}")` : '';
    }
    if (colHeroPoster) {
      colHeroPoster.replaceChildren();
      const pUrl = data.poster || data.parts?.[0]?.thumb || '';
      if (pUrl) {
        const img = document.createElement('img');
        img.src = pUrl;
        img.alt = '';
        colHeroPoster.append(img);
      }
    }
    renderCollectionHeroStats();
    renderCollectionParts();
  } catch (err) {
    if (err && err.name === 'AbortError') return;
    if (colPartsGrid) colPartsGrid.replaceChildren();
    if (colEmpty) {
      colEmpty.textContent = err.message || '暂时无法加载该系列详情';
      colEmpty.hidden = false;
    }
  }
}

if (colDialog) {
  colModalClose?.addEventListener('click', () => colDialog.close());
  colDialog.addEventListener('click', (e) => {
    if (e.target === colDialog) colDialog.close();
  });
  colDialog.addEventListener('close', () => {
    colController?.abort();
    if (colModalToast) colModalToast.hidden = true;
  });
  colMissingOnly?.addEventListener('change', () => renderCollectionParts());
  colSortSelect?.addEventListener('change', () => renderCollectionParts());
  colSubMissingBtn?.addEventListener('click', async () => {
    if (!activeCollection) return;
    const missing = (activeCollection.parts || []).filter((p) => !p.emby_in_library && !p.mp_subscribed && p.tmdb_id > 0);
    if (missing.length === 0) return;
    const ok = await confirmAction({
      title: `一键订阅《${activeCollection.name}》缺失影片？`,
      message: `将按 MoviePilot 默认规则依次添加 ${missing.length} 部未入库电影订阅：${missing.slice(0, 4).map((m) => m.title).join('、')}${missing.length > 4 ? ' 等' : ''}。`,
      confirmText: `订阅 ${missing.length} 部`,
      danger: false,
    });
    if (!ok) return;

    colSubMissingBtn.disabled = true;
    let added = 0;
    for (let i = 0; i < missing.length; i++) {
      const m = missing[i];
      colSubMissingBtn.textContent = `订阅中 ${i + 1}/${missing.length}…`;
      try {
        const data = await callMPAPI('/api/mp/subscribe', {
          tmdbid: m.tmdb_id,
          name: m.title,
          year: m.year || '',
          kind: 'movie',
        });
        m.mp_subscribed = true;
        m.mp_sub_id = data.subscription?.id || 0;
        m.mp_state = '订阅中';
        activeCollection.mp_count = (activeCollection.mp_count || 0) + 1;
        added++;
      } catch {
        // continue remaining items
      }
    }
    listsCache.collections = null;
    renderCollectionHeroStats();
    renderCollectionParts();
    showToast(added > 0 ? `已添加 ${added} 部 MoviePilot 电影订阅` : '批量订阅未成功，请检查 MoviePilot 连接');
  });
}

export async function loadMovieCollectionBanner(work) {
  if (!modalCollectionBanner) return;
  bannerController?.abort();
  modalCollectionBanner.hidden = true;
  modalCollectionBanner.replaceChildren();
  if (!work || work.kind !== 'movie' || !(work.tmdbId > 0)) return;

  const controller = bannerController = new AbortController();
  try {
    const resp = await fetch(`/api/movie/${encodeURIComponent(work.tmdbId)}/collection`, {
      signal: controller.signal,
    });
    if (!resp.ok) return;
    const data = await resp.json().catch(() => ({}));
    if (controller.signal.aborted || !detailDialog?.open || !data.collection) return;
    const col = data.collection;

    modalCollectionBanner.replaceChildren();
    modalCollectionBanner.classList.toggle('is-complete', Boolean(data.emby_configured && col.total_count > 0 && col.emby_count >= col.total_count));

    if (col.backdrop || col.poster) {
      const bg = document.createElement('div');
      bg.className = 'mcb-bg';
      bg.style.backgroundImage = `url("${col.backdrop || col.poster}")`;
      modalCollectionBanner.append(bg);
    }
    const scrim = document.createElement('div');
    scrim.className = 'mcb-scrim';
    modalCollectionBanner.append(scrim);

    const miniStack = document.createElement('div');
    miniStack.className = 'mcb-stack';
    const miniPosters = (col.posters && col.posters.length ? col.posters : [col.poster]).filter(Boolean).slice(0, 3);
    for (const src of miniPosters) {
      const img = document.createElement('img');
      img.className = 'mcb-stack-img';
      img.src = src;
      img.alt = '';
      miniStack.append(img);
    }
    modalCollectionBanner.append(miniStack);

    const body = document.createElement('div');
    body.className = 'mcb-body';
    const eyebrow = document.createElement('span');
    eyebrow.className = 'mcb-eyebrow';
    eyebrow.textContent = '所属系列合集';
    const name = document.createElement('strong');
    name.className = 'mcb-name';
    name.textContent = col.name;
    const meta = document.createElement('span');
    meta.className = 'mcb-meta';
    const parts = [`共 ${col.total_count} 部`];
    if (data.emby_configured) {
      parts.push(col.emby_count >= col.total_count ? 'Emby 已收齐 ✓' : `Emby 已收 ${col.emby_count}/${col.total_count}`);
    }
    if (col.year_range) parts.push(col.year_range);
    meta.textContent = parts.join(' · ');
    body.append(eyebrow, name, meta);

    if (data.emby_configured && col.total_count > 0) {
      const bar = document.createElement('div');
      bar.className = 'mcb-bar';
      const fill = document.createElement('div');
      fill.className = 'mcb-bar-fill';
      fill.style.width = `${Math.min(100, Math.round((col.emby_count / col.total_count) * 100))}%`;
      bar.append(fill);
      body.append(bar);
    }

    const arrow = document.createElement('span');
    arrow.className = 'mcb-arrow';
    arrow.setAttribute('aria-hidden', 'true');
    arrow.textContent = '›';

    modalCollectionBanner.append(body, arrow);
    modalCollectionBanner.onclick = () => {
      detailDialog?.close();
      void openCollectionModal(col.id, col);
    };
    modalCollectionBanner.hidden = false;
  } catch {
    // ignore optional collection lookup failure
  }
}

export function initListsPage() {
  const root = document.querySelector('[data-lists-page]');
  if (!root) return;

  const modeTabs = Array.from(root.querySelectorAll('[data-lists-mode]'));
  const filterPills = Array.from(root.querySelectorAll('[data-lists-filter]'));
  const heroDesc = document.getElementById('lists-hero-desc');
  const countBadge = document.getElementById('lists-count-badge');
  const meter = document.getElementById('lists-progress-meter');
  const ringFill = document.getElementById('lists-ring-fill');
  const ringPct = document.getElementById('lists-ring-pct');
  const meterTitle = document.getElementById('lists-meter-title');
  const meterSub = document.getElementById('lists-meter-sub');
  const searchInput = document.getElementById('lists-search-input');
  const stage = document.getElementById('lists-stage');

  const urlParams = new URLSearchParams(location.search);
  let mode = urlParams.get('mode') || 'collections';
  if (!['collections', 'douban', 'tmdb_top'].includes(mode)) mode = 'collections';
  let filter = 'all';
  let searchQuery = '';
  let remoteCollections = null;

  const setRing = (embyCount, totalCount, mpCount, embyOn) => {
    if (!meter) return;
    if (!embyOn || !(totalCount > 0)) {
      meter.hidden = true;
      return;
    }
    const pct = Math.min(100, Math.round((embyCount / totalCount) * 100));
    const circumference = 113.1;
    if (ringFill) ringFill.setAttribute('stroke-dashoffset', String(circumference * (1 - pct / 100)));
    if (ringPct) ringPct.textContent = `${pct}%`;
    if (meterTitle) meterTitle.textContent = `Emby 已收 ${embyCount} / ${totalCount}`;
    if (meterSub) meterSub.textContent = mpCount > 0 ? `MoviePilot 订阅中 ${mpCount} 部` : '片库实时核对';
    meter.hidden = false;
  };

  const renderSkeleton = (isPosters) => {
    if (!stage) return;
    const grid = document.createElement('div');
    grid.className = 'lists-skeleton-grid' + (isPosters ? ' is-posters' : '');
    const n = isPosters ? 12 : 6;
    for (let i = 0; i < n; i++) {
      const card = document.createElement('div');
      card.className = 'lists-skeleton-card ' + (isPosters ? 'is-poster' : 'is-collection');
      card.style.setProperty('--sk-i', String(i));
      card.innerHTML = isPosters
        ? '<div class="sk-box sk-poster-art"></div><div class="sk-lines"><span class="sk-box sk-title"></span><span class="sk-box sk-meta"></span></div>'
        : '<div class="sk-box sk-col-stack"></div><div class="sk-col-body"><span class="sk-box sk-tag"></span><span class="sk-box sk-title"></span><span class="sk-box sk-meta"></span><span class="sk-box sk-bar"></span></div>';
      grid.append(card);
    }
    stage.replaceChildren(grid);
  };

  const collectionsSig = (data) => {
    if (!data || !Array.isArray(data.collections)) return '';
    return `${data.emby_count}|${data.mp_count}|${data.collections.map((c) => `${c.id}:${c.emby_count}:${c.mp_count}`).join(',')}`;
  };

  const chartSig = (data) => {
    if (!data || !Array.isArray(data.items)) return '';
    return `${data.emby_count}|${data.mp_count}|${data.items.map((it) => `${it.tmdb_id}:${it.thumb ? 1 : 0}:${it.emby_in_library ? 1 : 0}:${it.mp_subscribed ? 1 : 0}`).join(',')}`;
  };

  let lastRenderedSig = '';

  const renderCollections = (list, embyOn) => {
    if (!stage) return;
    const allItems = list || [];
    let items = allItems;
    if (filter === 'library') {
      items = items.filter((c) => c.emby_count > 0);
    } else if (filter === 'missing') {
      items = items.filter((c) => !embyOn || c.emby_count < c.total_count);
    } else if (filter === 'inlib') {
      items = items.filter((c) => c.total_count > 0 && c.emby_count >= c.total_count);
    } else if (filter === 'sub') {
      items = items.filter((c) => c.mp_count > 0);
    }
    if (searchQuery && remoteCollections === null) {
      const q = searchQuery.toLowerCase();
      items = items.filter((c) => (c.name || '').toLowerCase().includes(q) || (c.tag || '').toLowerCase().includes(q));
    }
    if (countBadge) {
      countBadge.textContent = items.length === allItems.length
        ? `共 ${allItems.length} 个系列`
        : `显示 ${items.length} / ${allItems.length} 个系列`;
    }
    if (items.length === 0) {
      const p = document.createElement('p');
      p.className = 'empty';
      p.textContent = searchQuery ? `未找到匹配「${searchQuery}」的系列电影。` : '当前筛选下没有系列电影。';
      stage.replaceChildren(p);
      return;
    }

    const ul = document.createElement('ul');
    ul.className = 'collection-grid';
    items.forEach((col, idx) => {
      const isComplete = embyOn && col.total_count > 0 && col.emby_count >= col.total_count;
      const li = document.createElement('li');
      const card = document.createElement('button');
      card.type = 'button';
      card.className = 'collection-card' + (isComplete ? ' is-complete' : '');
      card.style.setProperty('--i', String(idx));
      card.addEventListener('click', () => void openCollectionModal(col.id, col));

      if (col.backdrop || col.poster) {
        const bg = document.createElement('div');
        bg.className = 'col-card-bg';
        bg.style.backgroundImage = `url("${col.backdrop || col.poster}")`;
        card.append(bg);
      }
      const scrim = document.createElement('div');
      scrim.className = 'col-card-scrim';
      card.append(scrim);

      const stack = document.createElement('div');
      stack.className = 'col-stack';
      const posters = (col.posters && col.posters.length ? col.posters : [col.poster]).filter(Boolean).slice(0, 3);
      for (const src of posters) {
        const img = document.createElement('img');
        img.className = 'col-stack-img';
        img.src = src;
        img.alt = '';
        img.loading = 'lazy';
        img.decoding = 'async';
        stack.append(img);
      }

      const info = document.createElement('div');
      info.className = 'col-card-info';
      const top = document.createElement('div');
      top.className = 'col-card-top';
      if (col.tag) {
        const tag = document.createElement('span');
        tag.className = 'col-card-tag';
        tag.textContent = col.tag;
        top.append(tag);
      }
      if (isComplete) {
        const done = document.createElement('span');
        done.className = 'col-card-done';
        done.textContent = '已收齐 ✓';
        top.append(done);
      }
      const h3 = document.createElement('h3');
      h3.className = 'col-card-title';
      h3.textContent = col.name;
      const meta = document.createElement('div');
      meta.className = 'col-card-meta';
      meta.textContent = [`共 ${col.total_count} 部`, col.year_range].filter(Boolean).join(' · ');
      info.append(top, h3, meta);

      if (embyOn && col.total_count > 0) {
        const pct = Math.min(100, Math.round((col.emby_count / col.total_count) * 100));
        const prog = document.createElement('div');
        prog.className = 'col-card-prog';
        const row = document.createElement('div');
        row.className = 'col-card-prog-row';
        const left = document.createElement('span');
        left.textContent = `Emby ${col.emby_count} / ${col.total_count}`;
        const right = document.createElement('span');
        right.textContent = col.mp_count > 0 ? `订阅中 ${col.mp_count}` : `${pct}%`;
        row.append(left, right);
        const bar = document.createElement('div');
        bar.className = 'col-card-bar';
        const fill = document.createElement('div');
        fill.className = 'col-card-bar-fill';
        fill.style.width = `${pct}%`;
        bar.append(fill);
        prog.append(row, bar);
        info.append(prog);
      }

      card.append(stack, info);
      li.append(card);
      ul.append(li);
    });
    stage.replaceChildren(ul);
  };

  const renderChart = (data) => {
    if (!stage) return;
    const allItems = data.items || [];
    let items = allItems;
    if (filter === 'missing') {
      items = items.filter((it) => !it.emby_in_library);
    } else if (filter === 'inlib') {
      items = items.filter((it) => it.emby_in_library);
    } else if (filter === 'sub') {
      items = items.filter((it) => it.mp_subscribed);
    }
    if (searchQuery) {
      const q = searchQuery.toLowerCase();
      items = items.filter((it) =>
        (it.title || '').toLowerCase().includes(q) ||
        (it.year || '').includes(q) ||
        (it.quote || '').toLowerCase().includes(q)
      );
    }
    if (countBadge) {
      countBadge.textContent = items.length === allItems.length
        ? `共 ${allItems.length} 部`
        : `显示 ${items.length} / ${allItems.length} 部`;
    }
    if (items.length === 0) {
      const p = document.createElement('p');
      p.className = 'empty';
      p.textContent = '没有符合当前筛选条件的影片。';
      stage.replaceChildren(p);
      return;
    }

    const ol = document.createElement('ol');
    ol.className = 'chart-grid';
    items.forEach((item, idx) => {
      const li = document.createElement('li');
      li.className = 'chart-card' + (item.emby_in_library ? ' is-inlib' : '');
      li.style.setProperty('--i', String(idx));
      li.tabIndex = 0;
      li.setAttribute('role', 'button');
      li.setAttribute('aria-label', `#${item.rank} ${item.title}`);

      const posterWrap = document.createElement('div');
      posterWrap.className = 'chart-poster-wrap';
      if (item.thumb || item.poster) {
        const img = document.createElement('img');
        img.src = item.thumb || item.poster;
        img.alt = '';
        img.loading = 'lazy';
        img.decoding = 'async';
        posterWrap.append(img);
      }

      const rank = document.createElement('span');
      rank.className = 'chart-rank' + (item.rank === 1 ? ' is-top1' : item.rank === 2 ? ' is-top2' : item.rank === 3 ? ' is-top3' : '');
      rank.textContent = `#${item.rank}`;
      posterWrap.append(rank);

      if (item.emby_in_library) {
        const dot = document.createElement('span');
        dot.className = 'chart-emby-dot';
        dot.title = item.emby_res ? `Emby 已入库 · ${item.emby_res}` : 'Emby 已入库';
        dot.append(createCheckSvg());
        posterWrap.append(dot);
      } else if (item.mp_subscribed) {
        const mpPill = document.createElement('span');
        mpPill.className = 'chart-mp-pill';
        mpPill.textContent = '订阅中';
        posterWrap.append(mpPill);
      }

      const scoreText = item.douban_rating ? `豆瓣 ${item.douban_rating}` : item.rating ? `★ ${item.rating}` : '';
      if (scoreText) {
        const score = document.createElement('span');
        score.className = 'chart-score-pill';
        score.textContent = scoreText;
        posterWrap.append(score);
      }

      if (item.pan_href) {
        const hoverBar = document.createElement('div');
        hoverBar.className = 'poster-hover-bar';
        const panLink = document.createElement('a');
        panLink.className = 'poster-hover-pan';
        panLink.href = item.pan_href;
        panLink.target = '_blank';
        panLink.rel = 'noopener';
        panLink.textContent = '搜盘';
        panLink.title = `去 re0 搜网盘《${item.title}》`;
        panLink.addEventListener('click', (e) => e.stopPropagation());
        hoverBar.append(panLink);
        posterWrap.append(hoverBar);
      }

      const body = document.createElement('div');
      body.className = 'chart-card-body';
      const title = document.createElement('h3');
      title.className = 'chart-card-title';
      title.textContent = item.title;
      title.title = item.title;
      const sub = document.createElement('p');
      sub.className = 'chart-card-sub';
      sub.textContent = item.quote ? `${item.year} · ${item.quote}` : [item.year, item.release_date].filter(Boolean).join(' · ');
      body.append(title, sub);

      li.append(posterWrap, body);
      const open = () => openListMovie(item);
      li.addEventListener('click', open);
      li.addEventListener('keydown', (e) => {
        if (e.key === 'Enter' || e.key === ' ') {
          e.preventDefault();
          open();
        }
      });
      ol.append(li);
    });
    stage.replaceChildren(ol);
  };

  const syncToolbarLabels = () => {
    const libraryPill = filterPills.find((p) => p.dataset.listsFilter === 'library');
    const missingPill = filterPills.find((p) => p.dataset.listsFilter === 'missing');
    const inlibPill = filterPills.find((p) => p.dataset.listsFilter === 'inlib');
    const subPill = filterPills.find((p) => p.dataset.listsFilter === 'sub');
    const embyOn = isEmbyConfigured();
    const mpOn = isMPConfigured();
    if (libraryPill) {
      libraryPill.hidden = !(mode === 'collections' && embyOn);
    }
    if (missingPill) {
      missingPill.textContent = mode === 'collections' ? '只看未收齐' : '只看未入库';
      missingPill.hidden = !embyOn;
    }
    if (inlibPill) {
      inlibPill.textContent = mode === 'collections' ? '已收齐' : '已入库';
      inlibPill.hidden = !embyOn;
    }
    if (subPill) subPill.hidden = !mpOn;
    if (searchInput) {
      searchInput.placeholder = mode === 'collections'
        ? '搜任意系列（如 黄飞鸿、驯龙高手、漫威）…'
        : '按片名、年份或短评筛选…';
    }
  };

  let warmPollTimer = null;
  const scheduleWarmPoll = (targetMode, url, attempt = 0) => {
    clearTimeout(warmPollTimer);
    if (attempt >= 5) return;
    warmPollTimer = setTimeout(async () => {
      if (!root.isConnected || mode !== targetMode) return;
      try {
        const resp = await fetch(url, {cache: 'no-store'});
        const fresh = await resp.json().catch(() => ({}));
        if (!root.isConnected || mode !== targetMode || !resp.ok || fresh.ok === false) return;
        listsCache[targetMode] = fresh;
        writeListsSnap(targetMode, fresh);
        if (targetMode === 'collections') {
          const nextSig = collectionsSig(fresh);
          setRing(fresh.emby_count || 0, fresh.total_movies || 0, fresh.mp_count || 0, Boolean(fresh.emby_configured));
          if (!searchQuery && remoteCollections === null && nextSig !== lastRenderedSig) {
            lastRenderedSig = nextSig;
            renderCollections(fresh.collections, Boolean(fresh.emby_configured));
          } else if (countBadge && !fresh.discovering && filter === 'all' && !searchQuery) {
            countBadge.textContent = `共 ${fresh.collections?.length || 0} 个系列`;
          }
        } else {
          const nextSig = chartSig(fresh);
          setRing(fresh.emby_count || 0, fresh.total_count || 0, fresh.mp_count || 0, Boolean(fresh.emby_configured));
          if (nextSig !== lastRenderedSig) {
            lastRenderedSig = nextSig;
            renderChart(fresh);
          }
        }
        if (fresh.discovering) {
          scheduleWarmPoll(targetMode, url, attempt + 1);
        }
      } catch {
        // ignore background poll error
      }
    }, 2500);
  };

  const loadMode = async () => {
    clearTimeout(warmPollTimer);
    for (const tab of modeTabs) {
      tab.setAttribute('aria-selected', String(tab.dataset.listsMode === mode));
    }
    syncToolbarLabels();

    if (mode === 'collections') {
      if (heroDesc) heroDesc.textContent = '自动发现 Emby 片库中的系列电影 + 36 个影史经典合集，也支持搜索 TMDB 全库任意系列。';
      const snap = listsCache.collections || readListsSnap('collections');
      if (snap && snap.collections?.length > 0) {
        listsCache.collections = snap;
        lastRenderedSig = collectionsSig(snap);
        setRing(snap.emby_count || 0, snap.total_movies || 0, snap.mp_count || 0, Boolean(snap.emby_configured));
        renderCollections(remoteCollections !== null ? remoteCollections : snap.collections, Boolean(snap.emby_configured));
      } else {
        lastRenderedSig = '';
        if (countBadge) countBadge.textContent = '系列合集 · 收集进度';
        renderSkeleton(false);
      }

      try {
        const resp = await fetch('/api/lists/collections', {cache: 'no-store'});
        const data = await resp.json().catch(() => ({}));
        if (!root.isConnected || mode !== 'collections') return;
        if (!resp.ok || data.ok === false) {
          throw new Error(data.error || '加载系列合集失败');
        }
        listsCache.collections = data;
        writeListsSnap('collections', data);
        setRing(data.emby_count || 0, data.total_movies || 0, data.mp_count || 0, Boolean(data.emby_configured));
        const nextSig = collectionsSig(data);
        if (!searchQuery && remoteCollections === null && nextSig !== lastRenderedSig) {
          lastRenderedSig = nextSig;
          renderCollections(data.collections, Boolean(data.emby_configured));
        }
        if (data.discovering && !searchQuery) {
          if (countBadge) countBadge.textContent = `已加载 ${data.collections?.length || 0} 个 · 后台补充中…`;
          scheduleWarmPoll('collections', '/api/lists/collections', 0);
        }
      } catch (err) {
        if (!listsCache.collections) {
          const p = document.createElement('p');
          p.className = 'empty';
          p.textContent = err.message || '加载系列合集失败';
          stage?.replaceChildren(p);
        }
      }
      return;
    }

    const cacheKey = mode;
    const chartUrl = `/api/lists/chart?id=${encodeURIComponent(mode)}`;
    if (heroDesc) {
      heroDesc.textContent = mode === 'douban'
        ? '豆瓣电影 Top 250 完整榜单，精确对齐 Emby 片库与 MoviePilot 订阅。'
        : 'TMDB 全球影迷高分榜 Top 100，一键查看片库覆盖率并补齐缺失佳作。';
    }
    if (countBadge) countBadge.textContent = mode === 'douban' ? '豆瓣 Top 250' : 'TMDB Top 100';

    const snap = listsCache[cacheKey] || readListsSnap(cacheKey);
    if (snap && snap.items?.length > 0) {
      listsCache[cacheKey] = snap;
      lastRenderedSig = chartSig(snap);
      setRing(snap.emby_count || 0, snap.total_count || 0, snap.mp_count || 0, Boolean(snap.emby_configured));
      renderChart(snap);
    } else {
      lastRenderedSig = '';
      renderSkeleton(true);
    }

    try {
      const resp = await fetch(chartUrl, {cache: 'no-store'});
      const data = await resp.json().catch(() => ({}));
      if (!root.isConnected || mode !== cacheKey) return;
      if (!resp.ok || data.ok === false) {
        throw new Error(data.error || '加载榜单失败');
      }
      listsCache[cacheKey] = data;
      writeListsSnap(cacheKey, data);
      setRing(data.emby_count || 0, data.total_count || 0, data.mp_count || 0, Boolean(data.emby_configured));
      const nextSig = chartSig(data);
      if (nextSig !== lastRenderedSig) {
        lastRenderedSig = nextSig;
        renderChart(data);
      }
      if (data.discovering) {
        scheduleWarmPoll(cacheKey, chartUrl, 0);
      }
    } catch (err) {
      if (!listsCache[cacheKey]) {
        const p = document.createElement('p');
        p.className = 'empty';
        p.textContent = err.message || '加载榜单失败';
        stage?.replaceChildren(p);
      }
    }
  };

  for (const tab of modeTabs) {
    tab.addEventListener('click', () => {
      const next = tab.dataset.listsMode || 'collections';
      if (next === mode) return;
      mode = next;
      filter = 'all';
      searchQuery = '';
      remoteCollections = null;
      if (searchInput) searchInput.value = '';
      for (const p of filterPills) p.setAttribute('aria-pressed', String(p.dataset.listsFilter === 'all'));
      const u = new URL(location.href);
      u.searchParams.set('mode', mode);
      history.replaceState(null, '', u);
      void loadMode();
    });
  }

  for (const pill of filterPills) {
    pill.addEventListener('click', () => {
      filter = pill.dataset.listsFilter || 'all';
      for (const p of filterPills) p.setAttribute('aria-pressed', String(p === pill));
      if (mode === 'collections' && listsCache.collections) {
        renderCollections(remoteCollections !== null ? remoteCollections : listsCache.collections.collections, Boolean(listsCache.collections.emby_configured));
      } else if (listsCache[mode]) {
        renderChart(listsCache[mode]);
      }
    });
  }

  searchInput?.addEventListener('input', () => {
    searchQuery = searchInput.value.trim();
    clearTimeout(listsSearchTimer);
    listsSearchController?.abort();

    if (mode !== 'collections') {
      if (listsCache[mode]) renderChart(listsCache[mode]);
      return;
    }
    if (!searchQuery) {
      remoteCollections = null;
      if (listsCache.collections) {
        renderCollections(listsCache.collections.collections, Boolean(listsCache.collections.emby_configured));
      }
      return;
    }
    // Instant local filter first, then live TMDB collection search
    remoteCollections = null;
    if (listsCache.collections) {
      renderCollections(listsCache.collections.collections, Boolean(listsCache.collections.emby_configured));
    }
    if (searchQuery.length >= 2) {
      listsSearchTimer = setTimeout(async () => {
        const controller = listsSearchController = new AbortController();
        try {
          const resp = await fetch(`/api/lists/collections/search?q=${encodeURIComponent(searchQuery)}`, {
            signal: controller.signal,
          });
          const data = await resp.json().catch(() => ({}));
          if (controller.signal.aborted || !data.ok) return;
          remoteCollections = data.collections || [];
          renderCollections(remoteCollections, Boolean(data.emby_configured));
        } catch {
          // keep local filter results
        }
      }, 300);
    }
  });

  void loadMode();
}
