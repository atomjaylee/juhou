import {state, actions, hasOpenModal, closeAllModals} from './state.js';
import {showToast, copyText, savePref, isEmbyConfigured} from './utils.js';
import {syncCardBadges, workFromCard} from './schedule.js';

const dialog = document.getElementById('detail-modal');
const mpDialog = document.getElementById('mp-detail-modal');

export function renderHiddenDrawer(hiddenItems) {
  const hiddenDrawer = document.querySelector('[data-hidden-drawer]');
  const hiddenCountEl = document.querySelector('[data-hidden-count]');
  const hiddenListEl = document.querySelector('[data-hidden-list]');
  if (!hiddenDrawer || !hiddenCountEl || !hiddenListEl) return;
  hiddenCountEl.textContent = String(hiddenItems.length);
  hiddenDrawer.hidden = hiddenItems.length === 0;
  hiddenListEl.replaceChildren();
  for (const item of hiddenItems) {
    const li = document.createElement('li');
    li.dataset.hiddenKey = item.key;
    const span = document.createElement('span');
    span.textContent = item.title || item.key;
    const btn = document.createElement('button');
    btn.type = 'button';
    btn.className = 'restore-btn';
    btn.dataset.unhideKey = item.key;
    btn.textContent = '恢复';
    btn.setAttribute('aria-label', '恢复显示');
    li.append(span, btn);
    hiddenListEl.append(li);
  }
}

document.addEventListener('click', async (e) => {
  const btn = e.target.closest('[data-unhide-key]');
  if (!btn) return;
  const key = btn.dataset.unhideKey;
  try {
    const data = await savePref(key, 'clear', '');
    renderHiddenDrawer(data.hidden || []);
    showToast('已恢复显示');
    void navigateTo(location.href, false);
  } catch {
    showToast('操作失败，请重试');
  }
});

function filterStorageKey() {
  const p = new URLSearchParams(location.search);
  if (p.get('tab') === 'movies') {
    const sec = (p.get('section') || 'radar').toLowerCase();
    return 'juhou.filter.movies.' + sec;
  }
  if (p.get('view') === 'following') return 'juhou.filter.following';
  const scope = p.get('scope')?.trim() === 'overseas' ? 'overseas' : 'domestic';
  if (p.get('view') === 'premieres') return 'juhou.filter.premieres.' + scope;
  return 'juhou.filter.calendar.' + scope;
}

function loadSavedFilters(key) {
  try {
    const raw = localStorage.getItem(key) || sessionStorage.getItem(key);
    return raw ? JSON.parse(raw) : {};
  } catch {
    return {};
  }
}

function saveFilters(key, state) {
  try {
    const empty = !state.region && !state.platform && !state.stage && !state.mpFilter && !state.hideEmby && (!state.movieSort || state.movieSort === 'date') && !state.onlyPremiere && !state.onlyReturning && !state.onlyFollowed && !state.onlyHighRated && !state.onlyFullSeason;
    if (empty) {
      localStorage.removeItem(key);
      sessionStorage.removeItem(key);
    } else {
      localStorage.setItem(key, JSON.stringify(state));
    }
  } catch {
    // Ignore storage quota / privacy mode failures.
  }
}

const filterSheet = document.getElementById('filter-sheet');
const filterDone = filterSheet.querySelector('[data-filter-done]');
filterSheet.addEventListener('click', e => {
  if (e.target === filterSheet || e.target.closest('[data-filter-close], [data-filter-done]')) {
    filterSheet.close();
  }
});
window.matchMedia('(max-width: 680px)').addEventListener('change', () => filterSheet.close());

function initFilterSheet(trigger, reset) {
  const panel = trigger.closest('[data-facet-panel]');
  const groups = panel.querySelectorAll('.filter-bar__toggles, .filter-bar__seg-pills, .filter-bar__facets, [data-movie-sort]');
  trigger.addEventListener('click', () => {
    // Move the original controls, including their listeners and pressed states.
    const slots = new Map();
    for (const control of [...groups, reset]) {
      const slot = document.createComment('filter');
      slots.set(control, slot);
      control.replaceWith(slot);
      if (control === reset) filterDone.before(control);
      else filterSheet.querySelector('.filter-options').append(control);
    }
    filterSheet.addEventListener('close', () => {
      for (const [control, slot] of slots) slot.replaceWith(control);
    }, {once: true});
    filterSheet.showModal();
  });
  panel.classList.add('has-sheet');
}

function compactFilmDates(cards) {
  // Schedule dates are Beijing dates. A month/day alone does not imply a year.
  const now = Date.now();
  const beijing = {timeZone: 'Asia/Shanghai'};
  const today = new Date(now).toLocaleDateString('sv-SE', beijing);
  const tomorrow = new Date(now + 86400000).toLocaleDateString('sv-SE', beijing);
  for (const card of cards) {
    const full = card.querySelector('.film-date');
    const parts = card.dataset.date?.match(/^(?:(\d{4})年)?(\d{1,2})月(\d{1,2})日(.*)$/);
    if (!full || !parts) continue;
    const [, year, month, day, extra] = parts;
    const md = month.padStart(2, '0') + '/' + day.padStart(2, '0');
    const iso = year + '-' + md.replace('/', '-');
    let date = md;
    if (year && year !== today.slice(0, 4)) date = year + '/' + md;
    else if (iso === today) date = '今天';
    else if (iso === tomorrow) date = '明天';
    const short = document.createElement('span');
    short.className = 'film-date-short';
    short.textContent = date + extra;
    if (card.dataset.region && date.length <= 5 && !extra) short.textContent += ' · ' + card.dataset.region;
    short.title = full.textContent;
    full.after(short);
  }
}

export function initPage() {
  state.applyFilter = () => {};
  state.syncFollowToggle = () => {};

  const singleGrid = document.querySelector('[data-filterable-grid]');
  const multiContainer = document.querySelector('[data-filterable-container]');
  const container = singleGrid || multiContainer;
  if (!container) return;

  const cards = singleGrid
    ? Array.from(singleGrid.querySelectorAll(':scope > .card'))
    : Array.from(multiContainer.querySelectorAll('.card'));
  cards.forEach((card, idx) => {
    card.style.setProperty('--i', String(Math.min(idx, 16)));
  });
  const dateGroups = multiContainer ? Array.from(multiContainer.querySelectorAll('[data-date-group]')) : [];
  const premiereSections = multiContainer ? Array.from(multiContainer.querySelectorAll('[data-premiere-section]')) : [];

  const regionRow = document.querySelector('[data-facet-region-row]');
  const regionWrap = document.querySelector('[data-facet-region]');
  const platformRow = document.querySelector('[data-facet-platform-row]');
  const platformWrap = document.querySelector('[data-facet-platform]');
  const dramaFilters = Boolean(document.querySelector('.drama-filters'));
  const mpFilterPills = Array.from(document.querySelectorAll('[data-mp-filter]'));
  const stageFilterPills = Array.from(document.querySelectorAll('[data-stage-filter]'));
  const hideEmbyToggle = document.querySelector('[data-hide-emby-toggle]');
  const movieSortSelect = document.querySelector('[data-movie-sort]');
  const followToggle = document.querySelector('[data-follow-toggle]');
  const premiereToggle = document.querySelector('[data-premiere-toggle]');
  const returningToggle = document.querySelector('[data-returning-toggle]');
  const highRatedToggle = document.querySelector('[data-high-rated-toggle]');
  const fullSeasonToggle = document.querySelector('[data-full-season-toggle]');
  const searchInput = document.querySelector('[data-grid-search]');
  const resetBtn = document.querySelector('[data-filter-reset]');
  const filterOpen = document.querySelector('[data-filter-open]');
  if (filterOpen) initFilterSheet(filterOpen, resetBtn);
  if (container.querySelector('.film-date')) compactFilmDates(cards);
  const countBadge = document.querySelector('.day-count');
  const filterEmpty = document.querySelector('.filter-empty');

  const pageScope = document.querySelector('[data-page-scope]')?.dataset.pageScope || '';
  const isMoviePage = pageScope === 'streaming' || pageScope === 'theater';
  const highRatedMin = isMoviePage ? 6.5 : 7.5;

  const storageKey = filterStorageKey();
  const saved = loadSavedFilters(storageKey);
  const defaultCountText = countBadge ? countBadge.textContent : '';

  let selectedRegion = typeof saved.region === 'string' ? saved.region : '';
  let selectedPlatform = typeof saved.platform === 'string' ? saved.platform : '';
  let selectedMPFilter = typeof saved.mpFilter === 'string' ? saved.mpFilter : '';
  let selectedStage = typeof saved.stage === 'string' ? saved.stage : '';
  let hideEmby = Boolean(saved.hideEmby);
  let movieSort = typeof saved.movieSort === 'string' ? saved.movieSort : 'date';
  let onlyPremiere = Boolean(saved.onlyPremiere);
  let onlyReturning = Boolean(saved.onlyReturning);
  let onlyFollowed = Boolean(saved.onlyFollowed);
  let onlyHighRated = Boolean(saved.onlyHighRated);
  let onlyFullSeason = Boolean(saved.onlyFullSeason);
  let platformsExpanded = false;

  function persistCurrentFilters() {
    saveFilters(storageKey, {
      region: selectedRegion,
      platform: selectedPlatform,
      mpFilter: selectedMPFilter,
      stage: selectedStage,
      hideEmby,
      movieSort,
      onlyPremiere,
      onlyReturning,
      onlyFollowed,
      onlyHighRated,
      onlyFullSeason,
    });
  }

  function makePill(label, count, active, onClick) {
    const btn = document.createElement('button');
    btn.type = 'button';
    btn.className = 'facet-pill';
    btn.setAttribute('aria-pressed', String(active));
    btn.append(document.createTextNode(label));
    if (count !== null && count !== undefined) {
      const s = document.createElement('small');
      s.textContent = String(count);
      btn.append(s);
    }
    btn.addEventListener('click', onClick);
    return btn;
  }

  function getActiveCards() {
    return cards.filter((c) => c.dataset.removed !== '1');
  }

  const regionOrder = ['国产剧', '美剧', '日剧', '韩剧', '英剧', '德剧', '法剧', '西剧', '加剧', '澳剧', '泰剧', '印剧', '北欧剧', '海外剧'];

  function computeRegionStats() {
    const counts = new Map();
    for (const card of getActiveCards()) {
      const r = (card.dataset.region || '').trim();
      if (r) counts.set(r, (counts.get(r) || 0) + 1);
    }
    const sorted = Array.from(counts.entries()).sort((a, b) => {
      const ia = regionOrder.indexOf(a[0]);
      const ib = regionOrder.indexOf(b[0]);
      if (ia !== -1 && ib !== -1) return ia - ib;
      if (ia !== -1) return -1;
      if (ib !== -1) return 1;
      return b[1] - a[1];
    });
    return {counts, sorted};
  }

  function computePlatformStats(regionFilter) {
    const counts = new Map();
    for (const card of getActiveCards()) {
      if (regionFilter && (card.dataset.region || '').trim() !== regionFilter) continue;
      for (const raw of (card.dataset.platforms || '').split('/')) {
        const p = raw.trim();
        if (p) counts.set(p, (counts.get(p) || 0) + 1);
      }
    }
    const sorted = Array.from(counts.entries()).sort((a, b) => b[1] - a[1] || a[0].localeCompare(b[0]));
    return {counts, sorted};
  }

  let prunedSaved = false;
  const initialRegions = computeRegionStats();
  if (selectedRegion && !initialRegions.counts.has(selectedRegion)) {
    selectedRegion = '';
    prunedSaved = true;
  }
  const initialPlatforms = computePlatformStats(selectedRegion);
  if (selectedPlatform && !initialPlatforms.counts.has(selectedPlatform)) {
    selectedPlatform = '';
    prunedSaved = true;
  }
  if (prunedSaved) {
    persistCurrentFilters();
  }

  const clearFacetLabel = dramaFilters ? '不限' : '全部';

  function selectRegion(nextRegion) {
    selectedRegion = nextRegion;
    const nextPlatforms = computePlatformStats(selectedRegion);
    if (selectedPlatform && !nextPlatforms.counts.has(selectedPlatform)) {
      selectedPlatform = '';
    }
    platformsExpanded = false;
    persistCurrentFilters();
    renderRegions();
    renderPlatforms();
    state.applyFilter();
  }

  function renderRegions() {
    if (!regionWrap || !regionRow) return;
    const {sorted: sortedRegions} = computeRegionStats();
    if (sortedRegions.length <= 1) {
      regionRow.hidden = true;
      regionWrap.replaceChildren();
      return;
    }
    regionRow.hidden = false;
    regionWrap.replaceChildren();
    regionWrap.append(makePill(clearFacetLabel, null, selectedRegion === '', () => {
      selectRegion('');
    }));
    for (const [label, count] of sortedRegions) {
      const text = dramaFilters && label === '国产剧' ? '国产' : label;
      regionWrap.append(makePill(text, count, selectedRegion === label, () => {
        selectRegion(selectedRegion === label ? '' : label);
      }));
    }
  }

  function selectPlatform(nextPlatform) {
    selectedPlatform = nextPlatform;
    persistCurrentFilters();
    renderPlatforms();
    state.applyFilter();
  }

  function renderPlatforms() {
    if (!platformWrap || !platformRow) return;
    const {sorted: sortedPlatforms} = computePlatformStats(selectedRegion);
    if (sortedPlatforms.length <= 1 && !selectedPlatform) {
      platformRow.hidden = true;
      platformWrap.replaceChildren();
      return;
    }
    platformRow.hidden = false;
    platformWrap.replaceChildren();
    platformWrap.append(makePill(clearFacetLabel, null, selectedPlatform === '', () => {
      selectPlatform('');
    }));
    for (const [label, count] of sortedPlatforms) {
      platformWrap.append(makePill(label, count, selectedPlatform === label, () => {
        selectPlatform(selectedPlatform === label ? '' : label);
      }));
    }
  }

  renderRegions();
  renderPlatforms();

  state.syncFollowToggle = () => {
    if (!followToggle) return;
    const followedCount = cards.filter((c) => !c.dataset.removed && c.dataset.followed === '1').length;
    if (followedCount > 0 || onlyFollowed) {
      followToggle.textContent = `★ 在追 (${followedCount})`;
      followToggle.setAttribute('aria-pressed', String(onlyFollowed));
      followToggle.hidden = false;
    } else {
      onlyFollowed = false;
      followToggle.setAttribute('aria-pressed', 'false');
      followToggle.hidden = true;
    }
  };

  if (followToggle) {
    state.syncFollowToggle();
    followToggle.addEventListener('click', () => {
      onlyFollowed = !onlyFollowed;
      followToggle.setAttribute('aria-pressed', String(onlyFollowed));
      persistCurrentFilters();
      state.applyFilter();
    });
  }

  if (premiereToggle) {
    const premiereCount = cards.filter((c) => c.dataset.premiere === '1').length;
    if ((premiereCount > 0 && premiereCount < cards.length) || onlyPremiere) {
      premiereToggle.textContent = `新剧 (${premiereCount})`;
      premiereToggle.setAttribute('aria-pressed', String(onlyPremiere));
      premiereToggle.hidden = false;
      premiereToggle.addEventListener('click', () => {
        onlyPremiere = !onlyPremiere;
        if (onlyPremiere && onlyReturning) {
          onlyReturning = false;
          returningToggle?.setAttribute('aria-pressed', 'false');
        }
        premiereToggle.setAttribute('aria-pressed', String(onlyPremiere));
        persistCurrentFilters();
        state.applyFilter();
      });
    }
  }

  if (returningToggle) {
    const returningCount = cards.filter((c) => c.dataset.returning === '1').length;
    if ((returningCount > 0 && returningCount < cards.length) || onlyReturning) {
      returningToggle.textContent = `回归 (${returningCount})`;
      returningToggle.setAttribute('aria-pressed', String(onlyReturning));
      returningToggle.hidden = false;
      returningToggle.addEventListener('click', () => {
        onlyReturning = !onlyReturning;
        if (onlyReturning && onlyPremiere) {
          onlyPremiere = false;
          premiereToggle?.setAttribute('aria-pressed', 'false');
        }
        returningToggle.setAttribute('aria-pressed', String(onlyReturning));
        persistCurrentFilters();
        state.applyFilter();
      });
    }
  }

  if (highRatedToggle) {
    const highCount = cards.filter((c) => Number(c.dataset.rating || 0) >= highRatedMin).length;
    if (highCount > 0 || onlyHighRated) {
      highRatedToggle.textContent = `★ ${highRatedMin}+ (${highCount})`;
      highRatedToggle.setAttribute('aria-pressed', String(onlyHighRated));
      highRatedToggle.hidden = false;
      highRatedToggle.addEventListener('click', () => {
        onlyHighRated = !onlyHighRated;
        highRatedToggle.setAttribute('aria-pressed', String(onlyHighRated));
        persistCurrentFilters();
        state.applyFilter();
      });
    }
  }

  if (hideEmbyToggle) {
    const inLibCount = cards.filter((c) => c.dataset.embyInLibrary === '1').length;
    if (inLibCount > 0 || hideEmby) {
      hideEmbyToggle.textContent = `隐藏入库 (${inLibCount})`;
      hideEmbyToggle.setAttribute('aria-pressed', String(hideEmby));
      hideEmbyToggle.hidden = false;
      hideEmbyToggle.addEventListener('click', () => {
        hideEmby = !hideEmby;
        hideEmbyToggle.setAttribute('aria-pressed', String(hideEmby));
        persistCurrentFilters();
        state.applyFilter();
      });
    } else {
      hideEmbyToggle.hidden = true;
    }
  }

  if (stageFilterPills.length > 0) {
    for (const pill of stageFilterPills) {
      const val = pill.dataset.stageFilter || '';
      pill.setAttribute('aria-pressed', String(val === selectedStage));
      pill.addEventListener('click', () => {
        selectedStage = val;
        for (const p of stageFilterPills) {
          p.setAttribute('aria-pressed', String((p.dataset.stageFilter || '') === selectedStage));
        }
        persistCurrentFilters();
        state.applyFilter();
      });
    }
  }

  function applyMovieSort() {
    if (!singleGrid || !movieSortSelect) return;
    const ordered = Array.from(cards);
    ordered.sort((a, b) => {
      if (movieSort === 'rating') {
        const ra = Number(a.dataset.rating || 0);
        const rb = Number(b.dataset.rating || 0);
        if (rb !== ra) return rb - ra;
      }
      const aUp = a.dataset.releaseStage === 'upcoming';
      const bUp = b.dataset.releaseStage === 'upcoming';
      if (aUp !== bUp) return aUp ? 1 : -1;
      const da = a.dataset.releaseDay || '';
      const db = b.dataset.releaseDay || '';
      if (da !== db) return aUp ? da.localeCompare(db) : db.localeCompare(da);
      return (a.dataset.title || '').localeCompare(b.dataset.title || '', 'zh-CN');
    });
    for (const el of ordered) {
      singleGrid.append(el);
    }
  }

  if (movieSortSelect) {
    movieSortSelect.value = movieSort === 'rating' ? 'rating' : 'date';
    if (movieSort === 'rating') applyMovieSort();
    movieSortSelect.addEventListener('change', () => {
      movieSort = movieSortSelect.value === 'rating' ? 'rating' : 'date';
      persistCurrentFilters();
      applyMovieSort();
      state.applyFilter();
    });
  }

  if (fullSeasonToggle) {
    const fullCount = cards.filter((c) => c.dataset.fullSeason === '1').length;
    if (fullCount > 0 || onlyFullSeason) {
      fullSeasonToggle.textContent = `全季放出 (${fullCount})`;
      fullSeasonToggle.setAttribute('aria-pressed', String(onlyFullSeason));
      fullSeasonToggle.hidden = false;
      fullSeasonToggle.addEventListener('click', () => {
        onlyFullSeason = !onlyFullSeason;
        fullSeasonToggle.setAttribute('aria-pressed', String(onlyFullSeason));
        persistCurrentFilters();
        state.applyFilter();
      });
    }
  }

  if (mpFilterPills.length > 0) {
    const validValues = new Set(mpFilterPills.map((p) => p.dataset.mpFilter || ''));
    if (!validValues.has(selectedMPFilter)) selectedMPFilter = '';
    for (const pill of mpFilterPills) {
      pill.setAttribute('aria-pressed', String((pill.dataset.mpFilter || '') === selectedMPFilter));
      pill.addEventListener('click', () => {
        selectedMPFilter = pill.dataset.mpFilter || '';
        for (const p of mpFilterPills) {
          p.setAttribute('aria-pressed', String((p.dataset.mpFilter || '') === selectedMPFilter));
        }
        persistCurrentFilters();
        state.applyFilter();
      });
    }
  }

  state.applyFilter = () => {
    const q = (searchInput?.value || '').trim().toLowerCase();
    const count = [selectedRegion, selectedPlatform, selectedMPFilter, selectedStage, hideEmby,
      onlyPremiere, onlyReturning, onlyFollowed, onlyHighRated, onlyFullSeason].filter(Boolean).length;
    const filtered = Boolean(count || q);
    const activeOptions = count + Number(movieSort === 'rating');
    if (resetBtn) resetBtn.hidden = !filtered && !activeOptions;
    if (filterOpen) {
      filterOpen.hidden = !activeOptions && !movieSortSelect && !mpFilterPills.length && !stageFilterPills.length &&
        ![hideEmbyToggle, followToggle, premiereToggle, returningToggle, highRatedToggle, fullSeasonToggle,
          regionRow, platformRow].some(el => el && !el.hidden);
      filterOpen.textContent = activeOptions ? `筛选 · ${activeOptions}` : '筛选';
    }

    let shown = 0;
    let totalActive = 0;
    for (const card of cards) {
      if (card.dataset.removed === '1') {
        card.hidden = true;
        continue;
      }
      totalActive++;
      const matchRegion = !selectedRegion || (card.dataset.region || '') === selectedRegion;
      const matchPlatform = !selectedPlatform || (card.dataset.platforms || '').split('/').map((s) => s.trim()).includes(selectedPlatform);
      const matchStage = !selectedStage || (card.dataset.releaseStage || '') === selectedStage;
      const matchHideEmby = !hideEmby || card.dataset.embyInLibrary !== '1';
      const matchPremiere = !onlyPremiere || card.dataset.premiere === '1';
      const matchReturning = !onlyReturning || card.dataset.returning === '1';
      const matchFollowed = !onlyFollowed || card.dataset.followed === '1';
      const matchHighRated = !onlyHighRated || Number(card.dataset.rating || 0) >= highRatedMin;
      const matchFullSeason = !onlyFullSeason || card.dataset.fullSeason === '1';
      let matchMP = true;
      if (selectedMPFilter === 'aired-lack') {
        matchMP = Number(card.dataset.mpAiredLack || 0) > 0 || (isEmbyConfigured() && Number(card.dataset.embyAiredLack || 0) > 0);
      }
      else if (selectedMPFilter === 'drama') matchMP = card.dataset.kind === 'drama';
      else if (selectedMPFilter === 'movie') matchMP = card.dataset.kind === 'movie';
      else if (selectedMPFilter === 'best') matchMP = card.dataset.mpBest === '1';
      const hay = `${card.dataset.title || ''} ${card.dataset.region || ''} ${card.dataset.platforms || ''} ${card.dataset.genres || ''}`.toLowerCase();
      const matchQuery = !q || hay.includes(q);
      const visible = matchRegion && matchPlatform && matchStage && matchHideEmby && matchPremiere && matchReturning && matchFollowed && matchHighRated && matchFullSeason && matchMP && matchQuery;
      card.hidden = !visible;
      if (visible) shown++;
    }

    if (dateGroups.length > 0) {
      for (const group of dateGroups) {
        const groupCards = Array.from(group.querySelectorAll('.card'));
        const visibleInGroup = groupCards.filter((c) => !c.hidden).length;
        group.hidden = visibleInGroup === 0;
        const badge = group.querySelector('[data-group-count]');
        if (badge) {
          badge.textContent = `${visibleInGroup} 部`;
          group.style.setProperty('--visible-cards', String(visibleInGroup));
        }
      }
      for (const sec of premiereSections) {
        const anyVisible = Array.from(sec.querySelectorAll('[data-date-group]')).some((g) => !g.hidden);
        sec.hidden = !anyVisible;
      }
    }

    if (filterOpen) filterDone.textContent = `查看 ${shown} 部`;
    if (filterEmpty) filterEmpty.hidden = shown > 0;
    if (countBadge) {
      const origTotal = Number(countBadge.dataset.total || cards.length);
      countBadge.classList.toggle('is-filtered', filtered);
      if (filtered || totalActive !== origTotal) {
        countBadge.textContent = filtered ? `${shown} / ${totalActive} 部` : `${totalActive} 部`;
        if (filtered) {
          const label = document.createElement('span');
          label.className = 'count-label';
          label.textContent = '已筛选 · 显示';
          countBadge.prepend(label);
        }
      } else {
        countBadge.textContent = defaultCountText;
      }
    }
  };

  searchInput?.addEventListener('input', state.applyFilter);
  resetBtn?.addEventListener('click', () => {
    selectedRegion = '';
    selectedPlatform = '';
    selectedMPFilter = '';
    selectedStage = '';
    hideEmby = false;
    movieSort = 'date';
    for (const p of mpFilterPills) {
      p.setAttribute('aria-pressed', String((p.dataset.mpFilter || '') === ''));
    }
    for (const p of stageFilterPills) {
      p.setAttribute('aria-pressed', String((p.dataset.stageFilter || '') === ''));
    }
    onlyPremiere = false;
    onlyReturning = false;
    onlyFollowed = false;
    onlyHighRated = false;
    onlyFullSeason = false;
    if (searchInput) searchInput.value = '';
    if (movieSortSelect) {
      movieSortSelect.value = 'date';
      applyMovieSort();
    }
    hideEmbyToggle?.setAttribute('aria-pressed', 'false');
    premiereToggle?.setAttribute('aria-pressed', 'false');
    returningToggle?.setAttribute('aria-pressed', 'false');
    followToggle?.setAttribute('aria-pressed', 'false');
    highRatedToggle?.setAttribute('aria-pressed', 'false');
    fullSeasonToggle?.setAttribute('aria-pressed', 'false');
    persistCurrentFilters();
    renderRegions();
    renderPlatforms();
    state.applyFilter();
  });

  state.applyFilter();
}

// Smooth SPA-like Navigation (Zero-Flicker Main Swap + View Transitions)
let navController = null;
const navProgress = document.getElementById('nav-progress');
let navProgressTimer = null;

function startNavProgress() {
  if (!navProgress) return;
  clearTimeout(navProgressTimer);
  navProgress.classList.remove('is-done');
  void navProgress.offsetWidth;
  navProgress.classList.add('is-loading');
}

function finishNavProgress() {
  if (!navProgress) return;
  navProgress.classList.remove('is-loading');
  navProgress.classList.add('is-done');
  clearTimeout(navProgressTimer);
  navProgressTimer = setTimeout(() => {
    navProgress.classList.remove('is-done');
  }, 360);
}

// Keep search terms in this tab only. Never snapshot settings fields or dialog contents.
history.scrollRestoration = 'manual';
const positions = new Map();
let pageId = history.state?.pageId ?? 0;
let sequence = 0;
history.replaceState({pageId}, '');

function position() {
  return {top: window.scrollY, query: document.querySelector('[data-grid-search]')?.value || ''};
}

// Each open layer consumes one Back. Replacing one dialog with another in the
// same task (e.g. a search result) keeps the same history entry.
let layers = [];
const dialogObserver = new MutationObserver(records => {
  layers = layers.filter(el => el.open);
  for (const {target} of records) {
    if (target.open && !layers.includes(target)) layers.push(target);
  }
  const depth = history.state?.modalDepth || 0;
  if (depth > layers.length) history.go(layers.length - depth);
  for (let i = depth; i < layers.length; i++) {
    history.pushState({pageId, modalDepth: i + 1}, '');
  }
});
for (const el of document.querySelectorAll('dialog')) {
  dialogObserver.observe(el, {attributes: true, attributeFilter: ['open']});
}

const updateButton = document.querySelector('[data-apply-update]');
const refreshButton = document.querySelector('.refresh-button');

function showPendingUpdate(pending) {
  updateButton.hidden = !pending;
  refreshButton.hidden = pending;
}

function pageInUse() {
  return hasOpenModal() || window.scrollY > 0 ||
    document.querySelector('[data-grid-search]')?.value ||
    document.querySelector('main :focus, [aria-expanded="true"], details[open]');
}

window.addEventListener('schedule-updated', () => {
  if (document.querySelector('.settings-page')) return;
  if (navController || pageInUse()) showPendingUpdate(true);
  else void navigateTo(location.href, false, {schedule: true});
});

updateButton.addEventListener('click', () => {
  void navigateTo(location.href, false, {schedule: true, explicit: true});
});

export async function navigateTo(href, push = true, {restore, schedule, explicit} = {}) {
  let targetURL;
  try {
    targetURL = new URL(href, location.href);
  } catch {
    location.href = href;
    return;
  }
  if (targetURL.origin !== location.origin) {
    location.href = href;
    return;
  }

  const newPage = push && targetURL.href !== location.href;
  navController?.abort();
  const controller = navController = new AbortController();
  startNavProgress();

  try {
    const resp = await fetch(targetURL.href, {
      signal: controller.signal,
      headers: {'X-Requested-With': 'fetch'},
    });
    if (!resp.ok) throw new Error('HTTP ' + resp.status);
    const contentType = resp.headers.get('content-type') || '';
    if (!contentType.includes('text/html')) throw new Error('Expected HTML');
    const html = await resp.text();
    if (controller.signal.aborted) return;

    const doc = new DOMParser().parseFromString(html, 'text/html');
    const nextMain = doc.querySelector('main.page-main');
    const currMain = document.querySelector('main.page-main');
    if (!nextMain || !currMain) throw new Error('Missing main');

    const nextTitle = doc.title;
    const nextTabHrefs = new Set(
      Array.from(doc.querySelectorAll('.tabs a[aria-current]')).map((a) => a.getAttribute('href'))
    );
    const nextScope = nextMain.dataset.pageScope;
    const nextAlert = doc.querySelector('[data-svc-alert-retry]');
    const nextToolsMenu = doc.querySelector('[data-tools-menu]');

    const commitSwap = () => {
      if (controller.signal.aborted) return;
      // Recheck after the fetch: the user may have opened a dialog in the meantime.
      if (schedule && (hasOpenModal() || (!explicit && pageInUse()))) {
        showPendingUpdate(true);
        return;
      }
      const current = position();
      if (newPage || restore !== undefined) positions.set(pageId, current);
      if (newPage) {
        pageId = Date.now() + '-' + ++sequence;
        history.pushState({pageId}, '', targetURL.href);
      } else if (restore !== undefined) {
        pageId = restore;
      }
      const saved = newPage || restore !== undefined ? positions.get(pageId) : current;
      showPendingUpdate(false);
      closeAllModals();
      closeToolsMenu();
      currMain.replaceWith(nextMain);
      if (nextTitle) document.title = nextTitle;
      for (const a of document.querySelectorAll('.tabs a, .mobile-tabbar a')) {
        if (nextTabHrefs.has(a.getAttribute('href'))) {
          a.setAttribute('aria-current', 'page');
        } else {
          a.removeAttribute('aria-current');
        }
      }
      const currAlert = document.querySelector('[data-svc-alert-retry]');
      const mastRight = document.querySelector('.mast-right');
      if (nextAlert && mastRight) {
        if (currAlert) currAlert.replaceWith(nextAlert);
        else mastRight.prepend(nextAlert);
      } else if (currAlert) {
        currAlert.remove();
      }
      const currToolsMenu = document.querySelector('[data-tools-menu]');
      if (nextToolsMenu && mastRight) {
        if (currToolsMenu) currToolsMenu.replaceWith(nextToolsMenu);
        else {
          const cmdTrigger = mastRight.querySelector('.cmd-trigger');
          if (cmdTrigger) cmdTrigger.after(nextToolsMenu);
          else mastRight.prepend(nextToolsMenu);
        }
      } else if (currToolsMenu) {
        currToolsMenu.remove();
      }
      window.initPosters?.(nextMain);
      initPage();
      const search = nextMain.querySelector('[data-grid-search]');
      if (search && saved?.query) {
        search.value = saved.query;
        state.applyFilter();
      }
      window.scrollTo({top: saved?.top || 0, behavior: 'instant'});
      if (nextScope) window.setRefreshScope?.(nextScope);
    };

    if (document.startViewTransition && !window.matchMedia('(prefers-reduced-motion: reduce)').matches) {
      const transition = document.startViewTransition(commitSwap);
      // Rapid Back/Forward can supersede an animation before its first frame.
      transition.ready.catch(err => {
        if (err.name !== 'AbortError') console.error(err);
      });
      await transition.updateCallbackDone;
    } else {
      commitSwap();
    }
  } catch (err) {
    if (controller.signal.aborted) return;
    if (schedule) {
      showPendingUpdate(true);
      if (explicit) showToast('排期加载失败，请重试');
    } else {
      location.href = targetURL.href;
    }
  } finally {
    if (navController === controller) {
      navController = null;
      finishNavProgress();
    }
  }
}

window.juhouNavigate = navigateTo;

function closeToolsMenu() {
  const menu = document.querySelector('[data-tools-menu]');
  if (!menu) return;
  const trigger = menu.querySelector('[data-tools-trigger]');
  const popover = menu.querySelector('#tools-popover');
  if (popover) popover.hidden = true;
  if (trigger) trigger.setAttribute('aria-expanded', 'false');
}

document.addEventListener('click', (e) => {
  const trigger = e.target.closest('[data-tools-trigger]');
  if (trigger) {
    e.stopPropagation();
    const menu = trigger.closest('[data-tools-menu]');
    const popover = menu?.querySelector('#tools-popover');
    if (!popover) return;
    const willOpen = popover.hidden;
    popover.hidden = !willOpen;
    trigger.setAttribute('aria-expanded', String(willOpen));
    return;
  }
  const toolItem = e.target.closest('.tools-item');
  if (toolItem) {
    closeToolsMenu();
    return;
  }
  const menu = document.querySelector('[data-tools-menu]');
  if (menu && !menu.contains(e.target)) {
    closeToolsMenu();
  }
});

document.addEventListener('keydown', (e) => {
  if (e.key === 'Escape') closeToolsMenu();
});

document.addEventListener('click', async (e) => {
  const alertBtn = e.target.closest('[data-svc-alert-retry]');
  if (alertBtn) {
    e.preventDefault();
    if (alertBtn.classList.contains('is-retrying')) return;
    alertBtn.classList.add('is-retrying');
    showToast('正在重试同步 MP / Emby…');
    try {
      const jobs = [];
      const main = document.querySelector('main.page-main');
      if (main?.dataset.mpConfigured === '1') {
        jobs.push(fetch('/api/mp/sync', {method: 'POST', headers: {'X-Juhou-Action': '1'}}).catch(() => {}));
      }
      if (main?.dataset.embyConfigured === '1') {
        jobs.push(fetch('/api/emby/sync', {method: 'POST', headers: {'X-Juhou-Action': '1'}}).catch(() => {}));
      }
      await Promise.all(jobs);
      showToast('同步请求已完成');
      await navigateTo(location.href, false);
    } finally {
      alertBtn.classList.remove('is-retrying');
    }
    return;
  }
});

document.addEventListener('click', (e) => {
  if (e.defaultPrevented || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey || e.button !== 0) return;
  const link = e.target.closest('.brand, .tabs a, .mobile-tabbar a, .seg-tabs a, .compact-week a, .today-link, .empty--rich a');
  if (!link) return;
  if (link.target && link.target !== '_self') return;
  const href = link.getAttribute('href');
  if (!href || href.startsWith('#')) return;
  e.preventDefault();
  void navigateTo(link.href, true);
});

window.addEventListener('popstate', ({state: entry}) => {
  if (entry?.pageId === pageId) {
    navController?.abort();
    while (layers.length > (entry.modalDepth || 0)) layers.pop().close();
    return;
  }
  void navigateTo(location.href, false, {restore: entry?.pageId ?? 0});
});


if (dialog || mpDialog) {
  document.addEventListener('click', (e) => {
    if (e.metaKey || e.ctrlKey || e.shiftKey || e.altKey || e.button !== 0) return;
    if (e.target.closest('.film-reference, .premiere-times a, .film-platforms a, .film-screenings a')) return;
    const link = e.target.closest('.card-link');
    if (!link) return;
    const card = link.closest('.card');
    if (!card) return;
    e.preventDefault();
    const work = workFromCard(card);
    if (work.mpSubscribed) {
      void actions.openMPModalWithWork(work, card);
    } else {
      actions.openModalWithWork(work, card);
    }
  });
}

// Back-to-top floating button
const backToTopBtn = document.getElementById('back-to-top');
if (backToTopBtn) {
  let topTicking = false;
  const syncBackToTop = () => {
    topTicking = false;
    backToTopBtn.hidden = window.scrollY < 420;
  };
  window.addEventListener('scroll', () => {
    if (!topTicking) {
      topTicking = true;
      requestAnimationFrame(syncBackToTop);
    }
  }, {passive: true});
  backToTopBtn.addEventListener('click', () => {
    window.scrollTo({top: 0, behavior: 'smooth'});
  });
  syncBackToTop();
}

// Mobile horizontal swipe between days
let touchStartX = 0;
let touchStartY = 0;
let touchEligible = false;

document.addEventListener('touchstart', (e) => {
  if (hasOpenModal() || e.touches.length !== 1) {
    touchEligible = false;
    return;
  }
  if (e.target.closest('.facet-pills, dialog, input, button')) {
    touchEligible = false;
    return;
  }
  touchStartX = e.touches[0].clientX;
  touchStartY = e.touches[0].clientY;
  touchEligible = true;
}, {passive: true});

document.addEventListener('touchend', (e) => {
  if (!touchEligible || !e.changedTouches.length) return;
  touchEligible = false;
  const dx = e.changedTouches[0].clientX - touchStartX;
  const dy = e.changedTouches[0].clientY - touchStartY;
  if (Math.abs(dx) < 64 || Math.abs(dx) < Math.abs(dy) * 1.8) return;
  const strip = Array.from(document.querySelectorAll('.calendar-strip a'));
  const idx = strip.findIndex((a) => a.getAttribute('aria-current') === 'date');
  if (idx < 0) return;
  const dir = dx < 0 ? 1 : -1;
  const next = strip[idx + dir];
  if (next) {
    void navigateTo(next.href, true);
  } else {
    const edge = document.querySelector(dir > 0 ? '[data-next-week]' : '[data-prev-week]');
    if (edge) void navigateTo(edge.href, true);
  }
}, {passive: true});


// Lazily attach poster-matched ambient glow layer on hover (zero initial DOM/GPU cost)
if (typeof document !== 'undefined') {
  const GLOW_HOST_SELECTOR = '.card, .rs-card-clickable';
  document.addEventListener('pointerover', (e) => {
    const host = e.target?.closest?.(GLOW_HOST_SELECTOR);
    if (!host) return;
    const img = host.querySelector('.card-picture > img, .rs-poster-wrap > img');
    const src = img?.currentSrc || img?.getAttribute('src');
    if (!src) return;
    let glow = host.querySelector(':scope > .poster-ambient-glow');
    if (!glow) {
      glow = document.createElement('span');
      glow.className = 'poster-ambient-glow';
      glow.setAttribute('aria-hidden', 'true');
      glow.style.backgroundImage = `url("${src.replace(/"/g, '\\"')}")`;
      host.prepend(glow);
      requestAnimationFrame(() => glow.classList.add('is-ready'));
    } else if (glow.dataset.src !== src) {
      glow.style.backgroundImage = `url("${src.replace(/"/g, '\\"')}")`;
      glow.classList.add('is-ready');
    }
    glow.dataset.src = src;
  });
}
