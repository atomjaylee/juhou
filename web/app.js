(() => {
  const toastEl = document.getElementById('toast');
  let activeToast;
  let toastTimer;

  function showToast(text) {
    const toast = mpPreSubDialog?.open
      ? mpPreSubToast
      : mpEpSearchDialog?.open
        ? mpEpSearchToast
        : mpDialog?.open
          ? mpModalToast
          : dialog?.open
            ? modalToast
            : toastEl;
    if (!toast) return;
    if (activeToast && activeToast !== toast) activeToast.hidden = true;
    activeToast = toast;
    toast.textContent = text;
    toast.hidden = false;
    clearTimeout(toastTimer);
    toastTimer = setTimeout(() => {
      toast.hidden = true;
    }, 2400);
  }

  async function copyText(text) {
    if (!text) return;
    try {
      await navigator.clipboard.writeText(text);
      showToast(`已复制：${text}`);
    } catch {
      const ta = document.createElement('textarea');
      ta.value = text;
      ta.style.position = 'fixed';
      ta.style.opacity = '0';
      (mpDialog?.open ? mpDialog : dialog?.open ? dialog : document.body).append(ta);
      ta.select();
      try {
        showToast(document.execCommand('copy') ? `已复制：${text}` : '复制失败');
      } finally {
        ta.remove();
      }
    }
  }

  async function savePref(key, state, title, watchedEp) {
    const payload = {key, state, title};
    if (typeof watchedEp === 'number') payload.watched_ep = watchedEp;
    const resp = await fetch('/prefs', {
      method: 'POST',
      headers: {
        'Content-Type': 'application/json',
        'X-Juhou-Action': '1',
      },
      body: JSON.stringify(payload),
    });
    if (!resp.ok) throw new Error('保存失败');
    return resp.json();
  }

  let applyFilter = () => {};
  let syncFollowToggle = () => {};

  function renderHiddenDrawer(hiddenItems) {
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

  function initPage() {
    applyFilter = () => {};
    syncFollowToggle = () => {};

    const singleGrid = document.querySelector('[data-filterable-grid]');
    const multiContainer = document.querySelector('[data-filterable-container]');
    const container = singleGrid || multiContainer;
    if (!container) return;

    const cards = singleGrid
      ? Array.from(singleGrid.querySelectorAll(':scope > .card'))
      : Array.from(multiContainer.querySelectorAll('.card'));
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
      applyFilter();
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
      applyFilter();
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
      const maxInlinePlatforms = dramaFilters ? sortedPlatforms.length : 9;
      const visibleList = platformsExpanded ? sortedPlatforms : sortedPlatforms.slice(0, maxInlinePlatforms);
      if (!platformsExpanded && selectedPlatform && !visibleList.some(([p]) => p === selectedPlatform)) {
        const match = sortedPlatforms.find(([p]) => p === selectedPlatform);
        if (match) visibleList.push(match);
      }
      for (const [label, count] of visibleList) {
        platformWrap.append(makePill(label, count, selectedPlatform === label, () => {
          selectPlatform(selectedPlatform === label ? '' : label);
        }));
      }
      const hiddenCount = sortedPlatforms.length - maxInlinePlatforms;
      if (hiddenCount > 0) {
        const moreBtn = document.createElement('button');
        moreBtn.type = 'button';
        moreBtn.className = 'facet-pill facet-more';
        moreBtn.textContent = platformsExpanded ? '收起 ▴' : `展开 +${hiddenCount} ▾`;
        moreBtn.addEventListener('click', () => {
          platformsExpanded = !platformsExpanded;
          renderPlatforms();
        });
        platformWrap.append(moreBtn);
      }
    }

    renderRegions();
    renderPlatforms();

    syncFollowToggle = () => {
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
      syncFollowToggle();
      followToggle.addEventListener('click', () => {
        onlyFollowed = !onlyFollowed;
        followToggle.setAttribute('aria-pressed', String(onlyFollowed));
        persistCurrentFilters();
        applyFilter();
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
          applyFilter();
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
          applyFilter();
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
          applyFilter();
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
          applyFilter();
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
          applyFilter();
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
          applyFilter();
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
          applyFilter();
        });
      }
    }

    applyFilter = () => {
      const q = (searchInput?.value || '').trim().toLowerCase();
      const filtered = Boolean(selectedRegion || selectedPlatform || selectedMPFilter || selectedStage || hideEmby || onlyPremiere || onlyReturning || onlyFollowed || onlyHighRated || onlyFullSeason || q);
      if (resetBtn) resetBtn.hidden = !filtered;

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
          if (badge) badge.textContent = `${visibleInGroup} 部`;
        }
        for (const sec of premiereSections) {
          const anyVisible = Array.from(sec.querySelectorAll('[data-date-group]')).some((g) => !g.hidden);
          sec.hidden = !anyVisible;
        }
      }

      if (filterEmpty) filterEmpty.hidden = shown > 0;
      if (countBadge) {
        const origTotal = Number(countBadge.dataset.total || cards.length);
        if (filtered || totalActive !== origTotal) {
          countBadge.textContent = filtered ? `显示 ${shown} / ${totalActive} 部` : `${totalActive} 部`;
        } else {
          countBadge.textContent = defaultCountText;
        }
      }
    };

    searchInput?.addEventListener('input', applyFilter);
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
      applyFilter();
    });

    if (selectedRegion || selectedPlatform || selectedStage || hideEmby || onlyPremiere || onlyReturning || onlyFollowed || onlyHighRated || onlyFullSeason) {
      applyFilter();
    }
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

  async function navigateTo(href, push = true) {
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

    const prevPathAndTab = location.search;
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
      if (!contentType.includes('text/html')) {
        location.href = targetURL.href;
        return;
      }
      const html = await resp.text();
      if (controller.signal.aborted) return;

      const doc = new DOMParser().parseFromString(html, 'text/html');
      const nextMain = doc.querySelector('main.page-main');
      const currMain = document.querySelector('main.page-main');
      if (!nextMain || !currMain) {
        location.href = targetURL.href;
        return;
      }

      const nextTitle = doc.title;
      const nextTabHrefs = new Set(
        Array.from(doc.querySelectorAll('.tabs a[aria-current]')).map((a) => a.getAttribute('href'))
      );
      const nextScope = nextMain.dataset.pageScope;
      const nextAlert = doc.querySelector('[data-svc-alert-retry]');

      const commitSwap = () => {
        if (confirmDialog?.open) confirmDialog.close();
        if (dialog?.open) dialog.close();
        if (mpDialog?.open) mpDialog.close();
        if (cmdDialog?.open) cmdDialog.close();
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
        window.initPosters?.(nextMain);
        initPage();
      };

      if (push && targetURL.href !== location.href) {
        history.pushState({}, '', targetURL.href);
      }

      if (document.startViewTransition && !window.matchMedia('(prefers-reduced-motion: reduce)').matches) {
        document.startViewTransition(commitSwap);
      } else {
        commitSwap();
      }
      finishNavProgress();
      if (nextScope) window.setRefreshScope?.(nextScope);
      if (targetURL.search !== prevPathAndTab && window.scrollY > 120) {
        window.scrollTo({top: 0, behavior: 'instant'});
      }
    } catch (err) {
      finishNavProgress();
      if (err && err.name === 'AbortError') return;
      location.href = targetURL.href;
    }
  }

  window.juhouNavigate = navigateTo;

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

  window.addEventListener('popstate', () => {
    void navigateTo(location.href, false);
  });

  // Unified Warm Editorial Modal + Full-Season Interactive Brushed Calendar + Progress Tracking
  const dialog = document.getElementById('detail-modal');
  const modalPoster = document.getElementById('modal-poster');
  const modalBadges = document.getElementById('modal-badges');
  const modalTitle = document.getElementById('modal-title');
  const modalPlatform = document.getElementById('modal-platform');
  const modalMeta = document.getElementById('modal-meta');
  const modalSub = document.getElementById('modal-sub');
  const modalScroll = document.getElementById('modal-scroll');
  const modalContent = document.getElementById('modal-content');
  const modalHeadOverview = document.getElementById('modal-head-overview');
  const modalOverviewToggle = document.getElementById('modal-overview-toggle');
  const modalOverview = document.getElementById('modal-overview');
  const modalSchedule = document.getElementById('modal-schedule');
  const modalExtra = document.getElementById('modal-extra');
  const modalCast = document.getElementById('modal-cast');
  const modalActions = document.getElementById('modal-actions');
  const modalFooterActions = document.getElementById('modal-footer-actions');
  const modalCopyFull = document.getElementById('modal-copy-full');
  const modalFollow = document.getElementById('modal-follow');
  const modalMpAction = document.getElementById('modal-mp-action');
  const modalHide = document.getElementById('modal-hide');
  const modalOpen = document.getElementById('modal-open');
  const modalEmbyOpen = document.getElementById('modal-emby-open');
  const modalTvPan = document.getElementById('modal-tv-pan');
  const modalTmdb = document.getElementById('modal-tmdb');
  const modalDouban = document.getElementById('modal-douban');
  const modalClose = document.getElementById('modal-close');
  const modalDone = document.getElementById('modal-done');
  const modalToast = document.getElementById('modal-toast');
  const actorModal = document.getElementById('actor-modal');
  const actorModalFrame = document.getElementById('actor-modal-frame');
  const actorModalLoading = document.getElementById('actor-modal-loading');
  const actorModalClose = document.getElementById('actor-modal-close');

  function buildEmbyPlayURL(itemId) {
    const main = document.querySelector('.page-main');
    const base = (main?.dataset.embyUrl || '').replace(/\/+$/, '');
    const serverId = main?.dataset.embyServerId || '';
    if (!base || !itemId) return '';
    return `${base}/web/index.html#!/item?id=${encodeURIComponent(itemId)}${serverId ? '&serverId=' + encodeURIComponent(serverId) : ''}`;
  }

  function buildTVPanURL(tmdbId, title) {
    const id = Number(tmdbId || 0);
    if (id > 0) return `https://re0.me/tmdb/tv/${id}`;
    if (title) return `https://re0.me/search?tab=media&query=${encodeURIComponent(title)}&page=1&type=tv`;
    return '';
  }

  // Dedicated MoviePilot Subscription Workbench Modal (#mp-detail-modal)
  const mpDialog = document.getElementById('mp-detail-modal');
  const mpModalHeader = document.getElementById('mp-modal-header');
  const mpModalPoster = document.getElementById('mp-modal-poster');
  const mpModalTitle = document.getElementById('mp-modal-title');
  const mpModalState = document.getElementById('mp-modal-state');
  const mpModalMeta = document.getElementById('mp-modal-meta');
  const mpModalUpdated = document.getElementById('mp-modal-updated');
  const mpModalPlatform = document.getElementById('mp-modal-platform');
  const mpModalDramaMeta = document.getElementById('mp-modal-drama-meta');
  const mpModalDramaSub = document.getElementById('mp-modal-drama-sub');
  const mpModalOverview = document.getElementById('mp-modal-overview');
  const mpModalOverviewToggle = document.getElementById('mp-modal-overview-toggle');
  const mpModalClose = document.getElementById('mp-modal-close');
  const mpModalDone = document.getElementById('mp-modal-done');
  const mpModalBody = document.getElementById('mp-modal-body');
  const mpModalOverviewColumn = document.getElementById('mp-modal-overview-column');
  const mpModalManagementMeta = document.getElementById('mp-modal-management-meta');
  const mpModalProgressCard = document.getElementById('mp-modal-progress-card');
  const mpModalCast = document.getElementById('mp-modal-cast');
  const mpModalCalendarCard = document.getElementById('mp-modal-calendar-card');
  const mpModalCalendarNote = document.getElementById('mp-modal-calendar-note');
  const mpModalSchedule = document.getElementById('mp-modal-schedule');
  const mpModalRulesCard = document.getElementById('mp-modal-rules-card');
  const mpModalSearchBtn = document.getElementById('mp-modal-search');
  const mpModalToggleStateBtn = document.getElementById('mp-modal-toggle-state');
  const mpModalCopyBtn = document.getElementById('mp-modal-copy');
  const mpModalDeleteBtn = document.getElementById('mp-modal-delete');
  const mpModalToast = document.getElementById('mp-modal-toast');

  const mpEpSearchDialog = document.getElementById('mp-ep-search-modal');
  const mpEpSearchTitle = document.getElementById('mp-ep-search-title');
  const mpEpSearchSub = document.getElementById('mp-ep-search-sub');
  const mpEpSearchClose = document.getElementById('mp-ep-search-close');
  const mpEpHistoryBox = document.getElementById('mp-ep-history-box');
  const mpEpSitesBar = document.getElementById('mp-ep-sites-bar');
  const mpEpSitesList = document.getElementById('mp-ep-sites-list');
  const mpEpSearchGo = document.getElementById('mp-ep-search-go');
  const mpEpSearchBar = document.getElementById('mp-ep-search-bar');
  const mpEpResSelect = document.getElementById('mp-ep-res-select');
  const mpEpQualSelect = document.getElementById('mp-ep-qual-select');
  const mpEpSiteSelect = document.getElementById('mp-ep-site-select');
  const mpEpExactToggle = document.getElementById('mp-ep-exact-toggle');
  const mpEpFreeToggle = document.getElementById('mp-ep-free-toggle');
  const mpEpKeywordInput = document.getElementById('mp-ep-keyword');

  // Pre-subscription setup modal (#mp-presub-modal): search PT sites for reference, then pick rules before adding subscription.
  const mpPreSubDialog = document.getElementById('mp-presub-modal');
  const mpPreSubPoster = document.getElementById('mp-presub-poster');
  const mpPreSubTitle = document.getElementById('mp-presub-title');
  const mpPreSubSub = document.getElementById('mp-presub-sub');
  const mpPreSubClose = document.getElementById('mp-presub-close');
  const mpPreSubSitesList = document.getElementById('mp-presub-sites-list');
  const mpPreSubEpisodeField = document.getElementById('mp-presub-ep-field');
  const mpPreSubEpisodeInput = document.getElementById('mp-presub-episode');
  const mpPreSubSearchGo = document.getElementById('mp-presub-search-go');
  const mpPreSubSearchResults = document.getElementById('mp-presub-search-results');
  const mpPreSubForm = document.getElementById('mp-presub-form');
  const mpPreSubCancel = document.getElementById('mp-presub-cancel');
  const mpPreSubSubmit = document.getElementById('mp-presub-submit');
  const mpPreSubToast = document.getElementById('mp-presub-toast');
  let mpPreSubState = null;
  let mpPreSubSearchController = null;
  const mpEpSortSelect = document.getElementById('mp-ep-sort');
  const mpEpSearchCount = document.getElementById('mp-ep-search-count');
  const mpEpSearchBody = document.getElementById('mp-ep-search-body');
  const mpEpSearchToast = document.getElementById('mp-ep-search-toast');

  const confirmDialog = document.getElementById('confirm-modal');
  const confirmTitle = document.getElementById('confirm-title');
  const confirmDesc = document.getElementById('confirm-desc');
  const confirmCancel = document.getElementById('confirm-cancel');
  const confirmOk = document.getElementById('confirm-ok');

  let activeCard = null;
  let activeWork = null;
  let mpDetailController = null;
  let mpCurrentDetail = null;
  let mpRulesEditing = false;
  let mpSitesCache = null;
  let mpEpSearchController = null;
  let mpEpHistoryController = null;
  const MP_SITES_STORAGE_KEY = 'juhou_mp_search_sites';
  let mpEpSearchState = {
    work: null,
    detail: null,
    ep: null,
    token: '',
    savePath: '',
    selectedSites: [],
    history: [],
    clearHistory: false,
    deleteDest: false,
    results: [],
    searched: false,
    exactOnly: false,
    freeOnly: false,
    resFilter: 'all',
    qualFilter: 'all',
    siteFilter: 'all',
    keyword: '',
    sort: 'default',
    pushed: new Set(),
  };
  let confirmResolver = null;
  let confirmAccepted = false;

  function confirmAction({title, message, confirmText = '确认', cancelText = '取消', danger = false}) {
    if (!confirmDialog || !confirmDialog.showModal) {
      return Promise.resolve(window.confirm(`${title}\n${message || ''}`));
    }
    if (confirmResolver) {
      const prev = confirmResolver;
      confirmResolver = null;
      prev(false);
    }
    confirmAccepted = false;
    if (confirmTitle) confirmTitle.textContent = title || '确认操作';
    if (confirmDesc) {
      confirmDesc.textContent = message || '';
      confirmDesc.hidden = !message;
    }
    if (confirmCancel) confirmCancel.textContent = cancelText;
    if (confirmOk) {
      confirmOk.textContent = confirmText;
      confirmOk.classList.toggle('btn--danger', Boolean(danger));
      confirmOk.classList.toggle('btn--primary', !danger);
    }
    confirmDialog.showModal();
    if (danger) {
      confirmCancel?.focus({preventScroll: true});
    } else {
      confirmOk?.focus({preventScroll: true});
    }
    return new Promise((resolve) => {
      confirmResolver = resolve;
    });
  }

  if (confirmDialog) {
    confirmOk?.addEventListener('click', () => {
      confirmAccepted = true;
      confirmDialog.close();
    });
    confirmCancel?.addEventListener('click', () => {
      confirmAccepted = false;
      confirmDialog.close();
    });
    confirmDialog.addEventListener('click', (e) => {
      if (e.target === confirmDialog) {
        confirmAccepted = false;
        confirmDialog.close();
      }
    });
    confirmDialog.addEventListener('close', () => {
      const resolve = confirmResolver;
      confirmResolver = null;
      const ok = confirmAccepted;
      confirmAccepted = false;
      if (resolve) resolve(ok);
    });
  }

  function isMPConfigured() {
    return document.querySelector('main.page-main')?.dataset.mpConfigured === '1';
  }

  function isEmbyConfigured() {
    return document.querySelector('main.page-main')?.dataset.embyConfigured === '1';
  }

  const MP_RESOLUTION_OPTIONS = [
    {label: '全部（跟随默认）', value: ''},
    {label: '4K', value: '4K|2160p|x2160'},
    {label: '1080p', value: '1080[pi]|x1080'},
    {label: '720p', value: '720[pi]|x720'},
  ];

  const MP_QUALITY_OPTIONS = [
    {label: '全部（跟随默认）', value: ''},
    {label: '蓝光原盘', value: 'Blu-?Ray.+?BMDV|BDMV|ISO'},
    {label: 'Remux', value: 'Remux'},
    {label: 'BluRay', value: 'Blu-?Ray'},
    {label: 'UHD', value: 'UHD|UltraHD'},
    {label: 'WEB-DL', value: 'WEB-?DL|WEB-?Rip'},
    {label: 'HDTV', value: 'HDTV'},
    {label: 'H265', value: '[Hx].?265|HEVC'},
    {label: 'H264', value: '[Hx].?264|AVC'},
  ];

  const MP_EFFECT_OPTIONS = [
    {label: '不限（跟随默认）', value: ''},
    {label: '杜比视界', value: 'Dolby[\\s.]*Vision|DOVI|[\\s.]DV[\\s.]'},
    {label: '杜比全景声', value: 'Dolby[\\s.]*Atmos|Atmos'},
    {label: 'HDR', value: '[\\s.]HDR|HDR10\\+?'},
    {label: 'SDR', value: '[\\s.]SDR[\\s.]'},
  ];

  function findRuleOptionLabel(options, value) {
    const raw = (value || '').trim();
    if (!raw) return '';
    const exact = options.find((opt) => opt.value === raw);
    if (exact) return exact.label;
    const byLabel = options.find((opt) => opt.value && opt.label.toLowerCase() === raw.toLowerCase());
    if (byLabel) return byLabel.label;
    return raw.replaceAll('|', ' / ');
  }

  function syncCardBadges(card, {followed, watchedEp, airedMax, mpSubscribed, mpSubId, mpState, mpTotal, mpLack, mpDownloaded, mpAiredLack, mpBest, mpQuality, doubanTotal, effectiveTotal, embyInLibrary, embyEp, embyAiredLack, embyRemaining, embyRes, embyZh}) {
    if (!card) return;
    if (typeof followed === 'boolean') {
      card.dataset.followed = followed ? '1' : '';
    }
    if (typeof watchedEp === 'number') {
      card.dataset.watchedEp = String(watchedEp);
    }
    if (typeof mpSubscribed === 'boolean') {
      card.dataset.mpSubscribed = mpSubscribed ? '1' : '';
      if (mpSubscribed) card.dataset.followed = '1';
    }
    if (typeof mpSubId === 'number') card.dataset.mpSubId = String(mpSubId);
    if (typeof mpState === 'string') card.dataset.mpState = mpState;
    if (typeof mpTotal === 'number') card.dataset.mpTotal = String(mpTotal);
    if (typeof mpLack === 'number') card.dataset.mpLack = String(mpLack);
    if (typeof mpDownloaded === 'number') card.dataset.mpDownloaded = String(mpDownloaded);
    if (typeof mpAiredLack === 'number') card.dataset.mpAiredLack = String(mpAiredLack);
    if (typeof mpBest === 'boolean') card.dataset.mpBest = mpBest ? '1' : '';
    if (typeof mpQuality === 'string') card.dataset.mpQuality = mpQuality;
    if (typeof doubanTotal === 'number') card.dataset.doubanTotal = String(doubanTotal);
    if (typeof effectiveTotal === 'number') card.dataset.effectiveTotal = String(effectiveTotal);
    if (typeof embyInLibrary === 'boolean') card.dataset.embyInLibrary = embyInLibrary ? '1' : '';
    if (typeof embyEp === 'number') card.dataset.embyEp = String(embyEp);
    if (typeof embyAiredLack === 'number') card.dataset.embyAiredLack = String(embyAiredLack);
    if (typeof embyRemaining === 'number') card.dataset.embyRemaining = String(embyRemaining);
    if (typeof embyRes === 'string') card.dataset.embyRes = embyRes;
    if (typeof embyZh === 'boolean') card.dataset.embyZh = embyZh ? '1' : '';

    const maxAired = typeof airedMax === 'number' ? airedMax : Number(card.dataset.airedMax || 0);
    const currWatched = Number(card.dataset.watchedEp || 0);
    const currFollowed = card.dataset.followed === '1';
    const currMPSub = card.dataset.mpSubscribed === '1';

    const pic = card.querySelector('.card-picture');
    if (!pic) return;
    let badges = pic.querySelector('.card-badges');
    if (!badges && (currFollowed || currWatched > 0 || currMPSub)) {
      badges = document.createElement('span');
      badges.className = 'card-badges';
      pic.append(badges);
    }
    if (!badges) return;

    for (const old of badges.querySelectorAll('.mp-band')) old.remove();

    if (currMPSub) {
      const existingFollow = badges.querySelector('.follow-band');
      if (existingFollow) existingFollow.remove();
      const existingUnwatched = badges.querySelector('.unwatched-band');
      if (existingUnwatched) existingUnwatched.remove();

      const total = Math.max(
        Number(card.dataset.effectiveTotal || 0),
        Number(card.dataset.totalEp || 0),
        Number(card.dataset.mpTotal || 0),
        Number(card.dataset.doubanTotal || 0),
      );
      const lack = Number(card.dataset.mpLack || 0);
      const isMovie = card.dataset.kind === 'movie';
      const embyOn = isEmbyConfigured();
      const embyInLib = card.dataset.embyInLibrary === '1';
      const curr = embyOn ? Number(card.dataset.embyEp || 0) : Number(card.dataset.mpDownloaded || 0);
      const effLack = embyOn
        ? Math.max(Number(card.dataset.embyAiredLack || 0), Number(card.dataset.mpAiredLack || 0))
        : Number(card.dataset.mpAiredLack || 0);

      const band = document.createElement('span');
      if (isMovie) {
        if (embyOn) {
          band.className = 'mp-band ' + (embyInLib ? 'mp-band--ok' : 'mp-band--sub');
          band.textContent = embyInLib ? 'Emby 已入库' : '订阅中';
        } else {
          band.className = 'mp-band ' + (lack === 0 ? 'mp-band--ok' : 'mp-band--sub');
          band.textContent = lack === 0 ? 'MP 已入库' : '订阅中';
        }
      } else if (effLack > 0) {
        band.className = 'mp-band mp-band--alert';
        band.textContent = `缺 ${effLack} 集`;
      } else if (total > 1) {
        const shownCurr = Math.min(curr, total);
        band.className = 'mp-band ' + (curr >= total ? 'mp-band--ok' : 'mp-band--sub');
        band.textContent = `${shownCurr} / ${total}`;
      } else if (curr > 0) {
        band.className = 'mp-band mp-band--sub';
        band.textContent = `${embyOn ? '已入库' : '已下'} ${curr} 集`;
      } else {
        band.className = 'mp-band mp-band--sub';
        band.textContent = '待更';
      }
      badges.prepend(band);
      if (card.dataset.mpBest === '1') {
        const wash = document.createElement('span');
        wash.className = 'mp-band mp-band--wash';
        wash.textContent = '洗版';
        band.after(wash);
      }
      return;
    }

    const existingFollow = badges.querySelector('.follow-band');
    if (currFollowed && !existingFollow) {
      const el = document.createElement('span');
      el.className = 'follow-band';
      el.textContent = '★ 在追';
      badges.prepend(el);
    } else if (!currFollowed && existingFollow) {
      existingFollow.remove();
    }

    const unwatched = currFollowed && currWatched > 0 && maxAired > currWatched ? maxAired - currWatched : 0;
    const existingUnwatched = badges.querySelector('.unwatched-band');
    if (unwatched > 0) {
      const el = existingUnwatched || document.createElement('span');
      el.className = 'unwatched-band';
      el.textContent = `待看 ${unwatched} 集`;
      if (!existingUnwatched) {
        const followEl = badges.querySelector('.follow-band');
        if (followEl) followEl.after(el);
        else badges.prepend(el);
      }
    } else if (existingUnwatched) {
      existingUnwatched.remove();
    }
  }

  function syncModalFollowButton(followed) {
    if (!modalFollow) return;
    modalFollow.textContent = followed ? '★ 已在追' : '★ 追更';
    modalFollow.classList.toggle('btn--followed', followed);
    modalFollow.setAttribute('aria-pressed', String(followed));
  }

  function parseISODateUTC(str) {
    const m = /^(\d{4})-(\d{2})-(\d{2})$/.exec(str);
    if (!m) return null;
    return new Date(Date.UTC(Number(m[1]), Number(m[2]) - 1, Number(m[3])));
  }

  function createAiringRun(startCol, endCol) {
    const run = document.createElement('div');
    run.className = 'sched-cal-run';
    run.setAttribute('aria-hidden', 'true');
    run.style.gridColumn = `${startCol + 1} / ${endCol + 2}`;
    return run;
  }

  function formatEpisodeRangeNums(nums) {
    if (!nums || nums.length === 0) return '';
    const minEp = nums[0];
    const maxEp = nums[nums.length - 1];
    return minEp === maxEp ? String(minEp) : `${minEp}–${maxEp}`;
  }

  function parseScheduleData(rawSchedule, rawDetail) {
    const dayMap = new Map();
    const monthKeys = new Set();
    const months = [];
    let currMonthKey = '';
    let fullSeason = false;

    if (rawDetail) {
      try {
        const parsed = JSON.parse(rawDetail);
        if (parsed && parsed.d && typeof parsed.d === 'object') {
          fullSeason = Boolean(parsed.full);
          const currDay = parsed.curr || '';
          for (const [isoDay, eps] of Object.entries(parsed.d)) {
            const dt = parseISODateUTC(isoDay);
            if (!dt || !Array.isArray(eps) || eps.length === 0) continue;
            const nums = eps.map((e) => Number(e.n)).filter((n) => n > 0).sort((a, b) => a - b);
            const epLabel = formatEpisodeRangeNums(nums);
            const isCurr = isoDay === currDay;
            dayMap.set(isoDay, {epLabel, isCurr, maxEp: nums[nums.length - 1] || 0, eps});
            const ym = isoDay.slice(0, 7);
            if (!monthKeys.has(ym)) {
              monthKeys.add(ym);
              months.push({year: dt.getUTCFullYear(), month: dt.getUTCMonth() + 1, key: ym});
            }
            if (isCurr) currMonthKey = ym;
          }
        }
      } catch {
        // Fallback to rawSchedule below.
      }
    }

    if (dayMap.size === 0 && rawSchedule) {
      for (const entry of rawSchedule.split(';').map((s) => s.trim()).filter(Boolean)) {
        const [isoDay, epStr, isCurr] = entry.split('|');
        if (!isoDay || !epStr) continue;
        const dt = parseISODateUTC(isoDay);
        if (!dt) continue;
        const epLabel = epStr.replace(/^第/, '').replace(/集$/, '');
        const tailNum = /(\d+)\s*$/.exec(epLabel);
        const maxEp = tailNum ? Number(tailNum[1]) : 0;
        dayMap.set(isoDay, {epLabel, isCurr: isCurr === '1', maxEp, eps: maxEp ? [{n: maxEp}] : []});
        const ym = isoDay.slice(0, 7);
        if (!monthKeys.has(ym)) {
          monthKeys.add(ym);
          months.push({year: dt.getUTCFullYear(), month: dt.getUTCMonth() + 1, key: ym});
        }
        if (isCurr === '1') currMonthKey = ym;
      }
    }

    months.sort((a, b) => a.key.localeCompare(b.key));
    return {dayMap, months, currMonthKey, fullSeason};
  }

  function renderModalSchedule(work, target = modalSchedule, {minDays = 2, trackProgress = true} = {}) {
    if (!target) return false;
    target.replaceChildren();
    const sheet = target.closest('.dialog-sheet, .mp-dialog-sheet');
    const scrollArea = target.closest('.dialog-scroll, .mp-modal-body');
    sheet?.style.removeProperty('--schedule-open-height');
    const {dayMap, months, currMonthKey, fullSeason} = parseScheduleData(work.schedule, work.seasonDetail);
    const minRequired = fullSeason ? 1 : minDays;
    if (dayMap.size < minRequired || months.length === 0) {
      target.hidden = true;
      return false;
    }

    let defaultIdx = currMonthKey ? months.findIndex((m) => m.key === currMonthKey) : months.length - 1;
    if (defaultIdx < 0) defaultIdx = months.length - 1;

    const beijingToday = new Date().toLocaleDateString('sv-SE', {timeZone: 'Asia/Shanghai'});
    let activeMonth = defaultIdx;
    let selectedDay = '';
    let calendarScrollTop = 0;

    const bar = document.createElement('div');
    bar.className = 'sched-cal-month-bar';
    const title = document.createElement('h3');
    title.className = 'sched-cal-month-title';
    title.id = target.id + '-month';
    title.setAttribute('aria-live', 'polite');

    const monthButtons = months.length > 1 ? [
      [-1, '‹', '上一个有排期的月份'],
      [1, '›', '下一个有排期的月份'],
    ].map(([step, icon, label]) => {
      const button = document.createElement('button');
      button.type = 'button';
      button.className = 'sched-cal-nav-btn';
      button.textContent = icon;
      button.setAttribute('aria-label', label);
      button.setAttribute('aria-controls', target.id + '-grid');
      button.addEventListener('click', () => {
        const next = activeMonth + step;
        if (!months[next]) return;
        if (selectedDay) selectScheduleDay('', null, false);
        renderMonth(next);
      });
      return button;
    }) : [];
    if (monthButtons.length) bar.append(monthButtons[0], title, monthButtons[1]);
    else bar.append(title);

    const grid = document.createElement('div');
    grid.id = target.id + '-grid';
    grid.className = 'sched-cal-grid';
    grid.setAttribute('role', 'table');
    grid.setAttribute('aria-labelledby', title.id);
    const weekdays = document.createElement('div');
    weekdays.className = 'sched-cal-weekdays';
    weekdays.setAttribute('role', 'row');
    for (const weekday of ['周日', '周一', '周二', '周三', '周四', '周五', '周六']) {
      const header = document.createElement('span');
      header.setAttribute('role', 'columnheader');
      header.textContent = weekday;
      weekdays.append(header);
    }
    const weeksWrap = document.createElement('div');
    weeksWrap.className = 'sched-cal-weeks';
    weeksWrap.setAttribute('role', 'rowgroup');
    grid.append(weekdays, weeksWrap);

    const drawer = document.createElement('div');
    drawer.className = 'sched-ep-drawer';
    drawer.id = target.id + '-episodes';
    drawer.tabIndex = -1;
    drawer.setAttribute('role', 'region');
    drawer.setAttribute('aria-label', '当天分集详情');
    drawer.hidden = true;

    target.append(bar, grid, drawer);

    function selectScheduleDay(day, cell, restorePosition = true) {
      const previousCell = weeksWrap.querySelector('.sched-cal-cell.is-selected');
      if (!selectedDay && day) {
        calendarScrollTop = scrollArea?.scrollTop || 0;
        if (sheet) sheet.style.setProperty('--schedule-open-height', `${sheet.getBoundingClientRect().height}px`);
      }
      selectedDay = day;
      previousCell?.classList.remove('is-selected');
      cell?.classList.add('is-selected');
      renderDrawer();

      if (!day) {
        sheet?.style.removeProperty('--schedule-open-height');
        if (restorePosition) {
          if (scrollArea) scrollArea.scrollTop = calendarScrollTop;
          previousCell?.focus({preventScroll: true});
        }
        return;
      }

      drawer.focus({preventScroll: true});
      if (!scrollArea) return;
      const viewport = scrollArea.getBoundingClientRect();
      const details = drawer.getBoundingClientRect();
      if (details.top >= viewport.top && details.bottom <= viewport.bottom) return;
      const alignTop = details.height > viewport.height - 16 || details.top < viewport.top;
      const distance = alignTop ? details.top - viewport.top - 8 : details.bottom - viewport.bottom + 8;
      const reduceMotion = window.matchMedia('(prefers-reduced-motion: reduce)').matches;
      scrollArea.scrollBy({top: distance, behavior: reduceMotion ? 'auto' : 'smooth'});
    }

    function renderDrawer() {
      drawer.replaceChildren();
      if (!selectedDay || !dayMap.has(selectedDay)) {
        drawer.hidden = true;
        return;
      }
      const info = dayMap.get(selectedDay);
      const dt = parseISODateUTC(selectedDay);
      const dateTitle = dt ? `${dt.getUTCMonth() + 1}月${dt.getUTCDate()}日` : selectedDay;

      const head = document.createElement('div');
      head.className = 'sched-ep-drawer-head';
      const label = document.createElement('span');
      label.className = 'sched-ep-drawer-date';
      label.textContent = `${dateTitle} · 第 ${info.epLabel} 集`;
      const actions = document.createElement('div');
      actions.className = 'sched-ep-drawer-actions';
      head.append(label, actions);

      if (trackProgress && info.maxEp > 0) {
        const progBtn = document.createElement('button');
        progBtn.type = 'button';
        const currWatched = work.watchedEp || 0;
        const alreadyDone = currWatched >= info.maxEp;
        progBtn.className = 'sched-ep-progress-btn' + (alreadyDone ? ' is-done' : '');
        progBtn.textContent = alreadyDone ? `已看至 ${currWatched} 集 ✓` : `标记至 ${info.maxEp} 集`;
        progBtn.addEventListener('click', async () => {
          const nextWatched = currWatched >= info.maxEp ? Math.max(0, info.maxEp - (info.eps?.length || 1)) : info.maxEp;
          try {
            await savePref(work.key, 'progress', work.title, nextWatched);
            work.watchedEp = nextWatched;
            work.followed = true;
            syncModalFollowButton(true);
            syncCardBadges(activeCard, {followed: true, watchedEp: nextWatched, airedMax: work.airedMax});
            syncFollowToggle();
            applyFilter();
            renderMonth(activeMonth);
            renderDrawer();
            showToast(nextWatched > 0 ? `已标记《${work.title}》看到第 ${nextWatched} 集` : `已清除观影进度`);
          } catch {
            showToast('保存进度失败');
          }
        });
        actions.append(progBtn);
      }

      const close = document.createElement('button');
      close.type = 'button';
      close.className = 'btn btn--sm btn--ghost';
      close.textContent = '收起';
      close.setAttribute('aria-label', '收起分集详情');
      close.addEventListener('click', () => selectScheduleDay(''));
      actions.append(close);

      const list = document.createElement('div');
      list.className = 'sched-ep-list';
      const eps = info.eps && info.eps.length ? info.eps : [];
      for (const ep of eps) {
        const item = document.createElement('div');
        item.className = 'sched-ep-item';
        const row = document.createElement('div');
        row.className = 'sched-ep-item-title';
        const nameSpan = document.createElement('span');
        nameSpan.textContent = ep.t ? `E${String(ep.n).padStart(2, '0')} · ${ep.t}` : `第 ${ep.n} 集`;
        row.append(nameSpan);
        if (ep.r > 0) {
          const rt = document.createElement('span');
          rt.className = 'sched-ep-item-runtime';
          rt.textContent = `${ep.r} 分钟`;
          row.append(rt);
        }
        item.append(row);
        if (ep.o) {
          const ov = document.createElement('p');
          ov.className = 'sched-ep-item-overview';
          ov.textContent = ep.o;
          item.append(ov);
        }
        list.append(item);
      }

      drawer.append(head);
      if (list.children.length > 0) drawer.append(list);
      drawer.hidden = false;
    }

    function renderMonth(idx) {
      activeMonth = idx;
      weeksWrap.replaceChildren();
      const {year, month} = months[idx];
      const ymPrefix = `${year}-${String(month).padStart(2, '0')}`;
      title.textContent = `${year}年${month}月`;
      if (monthButtons.length) {
        monthButtons[0].setAttribute('aria-disabled', String(idx === 0));
        monthButtons[1].setAttribute('aria-disabled', String(idx === months.length - 1));
      }

      const watchedEp = work.watchedEp || 0;
      const firstDow = new Date(Date.UTC(year, month - 1, 1)).getUTCDay();
      const daysInMonth = new Date(Date.UTC(year, month, 0)).getUTCDate();
      for (let weekStart = 1 - firstDow; weekStart <= daysInMonth; weekStart += 7) {
        const weekRow = document.createElement('div');
        weekRow.className = 'sched-cal-week';
        weekRow.setAttribute('role', 'row');
        let runStart = -1;

        for (let col = 0; col < 7; col++) {
          const dayNum = weekStart + col;
          const inMonth = dayNum > 0 && dayNum <= daysInMonth;
          const iso = inMonth ? `${ymPrefix}-${String(dayNum).padStart(2, '0')}` : '';
          const info = dayMap.get(iso);
          if (info) {
            if (runStart < 0) runStart = col;
          } else if (runStart >= 0) {
            weekRow.append(createAiringRun(runStart, col - 1));
            runStart = -1;
          }

          const cell = document.createElement('div');
          const isWatched = Boolean(info && watchedEp > 0 && info.maxEp > 0 && info.maxEp <= watchedEp);
          const isSelected = Boolean(info && selectedDay === iso);
          cell.className = 'sched-cal-cell'
            + (info ? (info.isCurr ? ' is-air is-current' : ' is-air') : '')
            + (isWatched ? ' is-watched' : '')
            + (isSelected ? ' is-selected' : '');
          cell.style.gridColumn = String(col + 1);
          cell.setAttribute('role', 'cell');
          weekRow.append(cell);
          if (!inMonth) continue;

          const isToday = iso === beijingToday;
          cell.setAttribute('aria-label', `${dayNum}日${info ? `，第${info.epLabel}集，点击查看详情` : ''}${isToday ? '，今天' : ''}`);
          if (isToday) cell.setAttribute('aria-current', 'date');

          const dayEl = document.createElement('span');
          dayEl.className = 'sched-cal-day';
          dayEl.textContent = String(dayNum);
          cell.append(dayEl);

          if (info) {
            const epEl = document.createElement('span');
            epEl.className = 'sched-cal-ep';
            epEl.textContent = info.epLabel;
            cell.append(epEl);
            cell.tabIndex = 0;
            cell.setAttribute('aria-controls', drawer.id);
            const toggleDay = () => {
              if (selectedDay === iso) selectScheduleDay('');
              else selectScheduleDay(iso, cell);
            };
            cell.addEventListener('click', toggleDay);
            cell.addEventListener('keydown', (e) => {
              if (e.key === 'Enter' || e.key === ' ') {
                e.preventDefault();
                toggleDay();
              }
            });
          }
        }
        if (runStart >= 0) weekRow.append(createAiringRun(runStart, 6));
        weeksWrap.append(weekRow);
      }
    }

    renderMonth(defaultIdx);
    target.hidden = false;
    return true;
  }

  function collectCardLogos(card) {
    const images = card?.querySelectorAll('.card-meta .logos img, .market-label .mini-logo, .film-platform-line .logos img');
    return Array.from(images || [], image => image.cloneNode());
  }

  function workFromCard(card) {
    const gridImgSrc = card.querySelector('.card-picture > img')?.currentSrc || card.querySelector('.card-picture > img')?.getAttribute('src') || '';
    return {
      key: card.dataset.key || '',
      tmdbId: Number(card.dataset.tmdbId || 0),
      kind: card.dataset.kind || 'drama',
      title: card.dataset.title || '',
      season: card.dataset.season || '',
      episodes: card.dataset.episodes || '',
      totalEp: Number(card.dataset.totalEp || 0),
      releaseNote: card.dataset.releaseNote || '',
      rating: card.dataset.rating || '',
      year: card.dataset.year || '',
      genres: card.dataset.genres || '',
      overview: card.dataset.overview || '',
      cast: JSON.parse(card.dataset.cast || '[]'),
      schedule: card.dataset.schedule || '',
      seasonDetail: card.dataset.seasonDetail || '',
      watchedEp: Number(card.dataset.watchedEp || 0),
      airedMax: Number(card.dataset.airedMax || 0),
      region: card.dataset.region || '',
      platforms: card.dataset.platforms || '',
      state: card.dataset.state || '',
      source: card.dataset.source || '',
      page: card.dataset.page || '',
      tmdb: card.dataset.tmdb || '',
      poster: gridImgSrc || card.dataset.poster || '',
      info: card.dataset.info || '',
      date: card.dataset.date || '',
      followed: card.dataset.followed === '1',
      mpSubscribed: card.dataset.mpSubscribed === '1',
      mpSubId: Number(card.dataset.mpSubId || 0),
      mpState: card.dataset.mpState || '',
      mpTotalEp: Number(card.dataset.mpTotal || 0),
      mpLackEp: Number(card.dataset.mpLack || 0),
      mpDownloadedEp: Number(card.dataset.mpDownloaded || 0),
      mpAiredLack: Number(card.dataset.mpAiredLack || 0),
      mpBestVersion: card.dataset.mpBest === '1',
      mpQuality: card.dataset.mpQuality || '',
      doubanTotalEp: Number(card.dataset.doubanTotal || 0),
      effectiveTotalEp: Number(card.dataset.effectiveTotal || 0),
      embyInLibrary: card.dataset.embyInLibrary === '1',
      embyItemId: card.dataset.embyItemId || '',
      embyEpCount: Number(card.dataset.embyEp || 0),
      embyAiredLack: Number(card.dataset.embyAiredLack || 0),
      embyRemaining: Number(card.dataset.embyRemaining || 0),
      embyResolution: card.dataset.embyRes || '',
      embyHasZhSub: card.dataset.embyZh === '1',
      logos: collectCardLogos(card),
    };
  }

  function syncModalMPControls(work) {
    const mpOn = isMPConfigured();
    const hasTmdb = Number(work.tmdbId || 0) > 0;
    const subbed = Boolean(work.mpSubscribed);

    if (mpOn && hasTmdb) {
      if (modalFollow) modalFollow.hidden = true;
      if (modalMpAction) {
        modalMpAction.hidden = subbed;
        modalMpAction.disabled = false;
      }
    } else {
      if (modalMpAction) modalMpAction.hidden = true;
      if (modalFollow) modalFollow.hidden = false;
    }
    return false;
  }

  const MP_SVG_NS = 'http://www.w3.org/2000/svg';
  const MP_PLATFORM_LOGO_MAP = [
    ['优酷', '/logos/youku.png', '优酷'],
    ['youku', '/logos/youku.png', '优酷'],
    ['爱奇艺', '/logos/iqiyi.png', '爱奇艺'],
    ['iqiyi', '/logos/iqiyi.png', '爱奇艺'],
    ['腾讯', '/logos/tencent.png', '腾讯视频'],
    ['tencent', '/logos/tencent.png', '腾讯视频'],
    ['芒果', '/logos/mango.png', '芒果TV'],
    ['mango', '/logos/mango.png', '芒果TV'],
    ['netflix', '/logos/netflix.png', 'Netflix'],
    ['猫眼', '/logos/maoyan.png', '猫眼'],
    ['maoyan', '/logos/maoyan.png', '猫眼'],
  ];
  const MP_EP_PAGE_SIZE = 50;
  let mpProgressViewState = {subId: 0, pageIdx: -1, missingOnly: false, highlightEp: 0, hasDetail: false};

  function createMPSvgEl(tag, attrs = {}) {
    const el = document.createElementNS(MP_SVG_NS, tag);
    for (const [k, v] of Object.entries(attrs)) {
      el.setAttribute(k, String(v));
    }
    return el;
  }

  function createMPHeaderIcon(kind) {
    const svg = createMPSvgEl('svg', {
      viewBox: '0 0 16 16',
      width: 13,
      height: 13,
      fill: 'none',
      'aria-hidden': 'true',
    });
    if (kind === 'tv') {
      svg.append(
        createMPSvgEl('rect', {x: 2, y: 3, width: 12, height: 8.5, rx: 1.7, stroke: 'currentColor', 'stroke-width': 1.35}),
        createMPSvgEl('path', {d: 'M5.5 13.5h5', stroke: 'currentColor', 'stroke-width': 1.35, 'stroke-linecap': 'round'}),
      );
      return svg;
    }
    if (kind === 'movie') {
      svg.append(
        createMPSvgEl('rect', {x: 2, y: 2.5, width: 12, height: 11, rx: 1.7, stroke: 'currentColor', 'stroke-width': 1.35}),
        createMPSvgEl('path', {d: 'M5 2.5v11M11 2.5v11M2 6h3M2 10h3M11 6h3M11 10h3', stroke: 'currentColor', 'stroke-width': 1.2}),
      );
      return svg;
    }
    if (kind === 'calendar') {
      svg.append(
        createMPSvgEl('rect', {x: 2.2, y: 3, width: 11.6, height: 10.6, rx: 1.8, stroke: 'currentColor', 'stroke-width': 1.35}),
        createMPSvgEl('path', {d: 'M5.2 1.8v2.2M10.8 1.8v2.2M2.4 6.2h11.2', stroke: 'currentColor', 'stroke-width': 1.3, 'stroke-linecap': 'round'}),
      );
      return svg;
    }
    if (kind === 'star') {
      svg.append(
        createMPSvgEl('path', {
          d: 'M8 1.8l1.85 3.76 4.15.6-3 2.93.71 4.13L8 11.27l-3.71 1.95.71-4.13-3-2.93 4.15-.6L8 1.8z',
          fill: '#D97706',
        }),
      );
      return svg;
    }
    if (kind === 'emby') {
      svg.append(
        createMPSvgEl('rect', {
          x: 2.3,
          y: 2.3,
          width: 11.4,
          height: 11.4,
          rx: 2.6,
          transform: 'rotate(45 8 8)',
          fill: '#52B54B',
        }),
        createMPSvgEl('polygon', {
          points: '6.7,5.2 11.1,8 6.7,10.8',
          fill: '#FFFFFF',
        }),
      );
      return svg;
    }
    if (kind === 'clock') {
      svg.append(
        createMPSvgEl('circle', {cx: 8, cy: 8, r: 5.8, stroke: 'currentColor', 'stroke-width': 1.35}),
        createMPSvgEl('path', {d: 'M8 4.8v3.4l2.2 1.4', stroke: 'currentColor', 'stroke-width': 1.35, 'stroke-linecap': 'round', 'stroke-linejoin': 'round'}),
      );
      return svg;
    }
    svg.append(
      createMPSvgEl('circle', {cx: 8, cy: 8, r: 5.8, stroke: 'currentColor', 'stroke-width': 1.3}),
      createMPSvgEl('polygon', {points: '6.6,5.5 10.6,8 6.6,10.5', fill: 'currentColor'}),
    );
    return svg;
  }

  function resolveMPHeaderPlatforms(work, platformStr) {
    const logos = [];
    const texts = [];
    const seenSrc = new Set();
    const seenText = new Set();

    const addLogo = (src, name) => {
      if (!src || seenSrc.has(src)) return;
      seenSrc.add(src);
      logos.push({src, name: name || ''});
      if (name) seenText.add(name.toLowerCase());
    };

    if (Array.isArray(work?.logos)) {
      for (const el of work.logos) {
        const src = el?.getAttribute?.('src') || el?.src || '';
        const name = (el?.alt || '').trim();
        addLogo(src, name);
      }
    }

    if (platformStr) {
      const parts = String(platformStr)
        .split(/[\/,、·]+/)
        .map((s) => s.trim())
        .filter(Boolean);
      for (const part of parts) {
        const lower = part.toLowerCase();
        const match = MP_PLATFORM_LOGO_MAP.find(([needle]) => lower.includes(needle));
        if (match) {
          addLogo(match[1], part || match[2]);
        } else if (!seenText.has(lower)) {
          seenText.add(lower);
          texts.push(part);
        }
      }
    }

    return {logos, texts};
  }

  function formatMPShortTimestamp(raw) {
    const s = String(raw || '').trim();
    const m = /^(\d{4}-\d{2}-\d{2}\s+\d{2}:\d{2}):\d{2}$/.exec(s);
    return m ? m[1] : s;
  }

  function appendMPMetaChip(parent, {icon, text, className = '', title = '', ariaLabel = ''}) {
    if (!parent) return null;
    const chip = document.createElement('span');
    chip.className = className ? `mp-meta-chip ${className}` : 'mp-meta-chip';
    if (title) chip.title = title;
    if (ariaLabel) chip.setAttribute('aria-label', ariaLabel);
    if (icon) chip.append(createMPHeaderIcon(icon));
    if (text) {
      const span = document.createElement('span');
      span.textContent = text;
      chip.append(span);
    }
    parent.append(chip);
    return chip;
  }

  function renderMPHeader(work, detail) {
    const sub = detail?.subscription;
    const title = sub?.name || work.title || '';
    const isMovie = work.kind === 'movie' || sub?.type === '电影';
    const season = sub?.season || (work.season ? Number(work.season) : 0);
    const year = sub?.year || work.year || '';
    const vote = sub?.vote > 0 ? sub.vote.toFixed(1) : work.rating;
    const subId = sub?.id || work.mpSubId || 0;
    const rawState = (sub?.state || (work.mpState === '已暂停' ? 'S' : 'R')).toUpperCase();
    const stateLabel = detail?.state_label || work.mpState || (rawState === 'S' ? '已暂停' : '订阅中');

    if (mpModalPoster) {
      mpModalPoster.replaceChildren();
      const posterURL = work.poster || sub?.poster || '';
      if (posterURL) {
        const img = document.createElement('img');
        img.src = posterURL;
        img.alt = '';
        mpModalPoster.append(img);
      }
    }
    if (mpModalTitle) mpModalTitle.textContent = title;
    if (mpModalState) {
      mpModalState.textContent = stateLabel || '订阅中';
      mpModalState.className = 'mp-modal-state ' + (rawState === 'S' ? 'is-paused' : 'is-running');
    }

    const platform = detail?.card_meta?.platforms || (work.platforms && !work.platforms.includes('订阅') ? work.platforms : '');
    const overview = isMovie ? '' : (work.overview || sub?.description || '');
    if (!mpDialog.open || mpModalOverview.textContent !== overview) {
      renderDetailOverview(mpModalOverview, mpModalOverviewToggle, overview);
    }
    if (isMovie) {
      mpModalPlatform.hidden = true;
      mpModalDramaMeta.hidden = true;
      mpModalDramaSub.hidden = true;
    } else {
      renderDetailPlatform({logos: work.logos, platforms: platform}, mpModalPlatform);
      renderDramaHeaderText({
        ...work,
        season,
        totalEp: detail?.effective_total_ep || work.totalEp || sub?.total_episode || work.mpTotalEp,
        rating: vote || detail?.card_meta?.rating,
        genres: detail?.card_meta?.genres || work.genres,
      }, mpModalDramaMeta, mpModalDramaSub);
    }
    if (mpModalMeta) {
      mpModalMeta.replaceChildren();
      if (isMovie) {
        appendMPMetaChip(mpModalMeta, {icon: 'movie', text: '电影', title: '类型：电影'});
      }
      if (year) {
        appendMPMetaChip(mpModalMeta, {icon: 'calendar', text: String(year), title: `年份：${year}`});
      }
      if (isMovie) {
        const {logos, texts} = resolveMPHeaderPlatforms(work, platform);
        if (logos.length > 0) {
          const chip = document.createElement('span');
          chip.className = logos.length > 1 ? 'mp-meta-chip is-logo is-logo-stack' : 'mp-meta-chip is-logo';
          const combinedLabel = logos.map((l) => l.name || '播出平台').join(' / ');
          chip.title = combinedLabel;
          chip.setAttribute('aria-label', combinedLabel);
          for (const lg of logos) {
            const label = lg.name || '播出平台';
            const img = document.createElement('img');
            img.className = 'mp-meta-logo';
            img.src = lg.src;
            img.alt = label;
            img.width = 14;
            img.height = 14;
            chip.append(img);
          }
          mpModalMeta.append(chip);
        }
        for (const pName of texts) {
          appendMPMetaChip(mpModalMeta, {icon: 'platform', text: pName, title: `平台：${pName}`});
        }
        if (vote) {
          appendMPMetaChip(mpModalMeta, {icon: 'star', text: String(vote), className: 'is-rating', title: `评分：${vote}`});
        }
      }
      if (detail?.emby_configured && detail?.emby_in_library) {
        const embyText = detail.emby_resolution
          ? (detail.emby_zh_sub ? `${detail.emby_resolution} · 中字` : detail.emby_resolution)
          : (detail.emby_zh_sub ? '已入库 · 中字' : '已入库');
        appendMPMetaChip(mpModalMeta, {
          icon: 'emby',
          text: embyText,
          className: 'is-emby',
          title: `Emby 已入库（${embyText}）`,
        });
      }
      mpModalMeta.hidden = !mpModalMeta.childElementCount;
    }

    if (mpModalUpdated) {
      const upd = sub?.last_update || sub?.date || '';
      if (upd) {
        mpModalUpdated.replaceChildren(
          createMPHeaderIcon('clock'),
          document.createTextNode(formatMPShortTimestamp(upd)),
        );
        mpModalUpdated.title = `更新于 ${upd}`;
        mpModalUpdated.setAttribute('aria-label', `更新于 ${upd}`);
        mpModalUpdated.hidden = false;
      } else {
        mpModalUpdated.replaceChildren();
        mpModalUpdated.hidden = true;
      }
    }

    if (mpModalToggleStateBtn) {
      const paused = rawState === 'S';
      mpModalToggleStateBtn.textContent = paused ? '恢复' : '暂停';
      mpModalToggleStateBtn.setAttribute('aria-label', paused ? '恢复订阅' : '暂停订阅');
      mpModalToggleStateBtn.dataset.targetState = paused ? 'R' : 'S';
      mpModalToggleStateBtn.disabled = !(subId > 0);
    }
    if (mpModalSearchBtn) mpModalSearchBtn.disabled = !(subId > 0);
    if (mpModalDeleteBtn) mpModalDeleteBtn.disabled = !(subId > 0);
  }

  function renderMPProgressCard(work, detail) {
    if (!mpModalProgressCard) return;
    mpModalProgressCard.replaceChildren();
    const sub = detail?.subscription;
    const isMovie = work.kind === 'movie' || sub?.type === '电影';
    const embyOn = Boolean(detail?.emby_configured ?? isEmbyConfigured());

    if (isMovie) {
      const lack = sub ? Number(sub.lack_episode || 0) : Number(work.mpLackEp || 0);
      const inEmby = Boolean(detail?.emby_in_library ?? work.embyInLibrary);
      const top = document.createElement('div');
      top.className = 'mp-prog-head';
      const title = document.createElement('span');
      title.className = 'mp-prog-title';
      title.textContent = '影片状态';
      const row = document.createElement('div');
      row.className = 'mp-stat-row';
      const pill = document.createElement('span');
      pill.className = 'mp-stat-pill ' + (lack > 0 ? 'is-muted' : 'is-done');
      pill.textContent = lack > 0 ? '等待检索' : 'MP 已完成';
      row.append(pill);
      if (embyOn && inEmby) {
        const embyPill = document.createElement('span');
        embyPill.className = 'mp-stat-pill is-emby-dot';
        const spec = detail?.emby_resolution || work.embyResolution;
        const zh = detail?.emby_zh_sub ?? work.embyHasZhSub;
        embyPill.textContent = spec ? `Emby 已入库 · ${spec}${zh ? ' · 中字' : ''}` : `Emby 已入库${zh ? ' · 中字' : ''}`;
        row.append(embyPill);
      }
      top.append(title, row);
      mpModalProgressCard.append(top);
      return;
    }

    let eps = Array.isArray(detail?.episodes) ? detail.episodes : [];
    const total = Math.max(
      detail?.effective_total_ep || 0,
      detail?.douban_total_ep || 0,
      sub?.total_episode || 0,
      work.effectiveTotalEp || 0,
      work.doubanTotalEp || 0,
      work.mpTotalEp || 0,
      work.totalEp || 0,
      eps.length,
    );
    const reliableTotal = total > 1;
    const downloaded = detail?.downloaded_ep ?? work.mpDownloadedEp ?? 0;
    const airedLack = detail?.aired_lack ?? work.mpAiredLack ?? 0;
    const totalLack = sub?.lack_episode ?? work.mpLackEp ?? Math.max(0, total - downloaded);

    if (eps.length === 0 && total > 0 && total <= 5000) {
      const startEp = sub?.start_episode > 0 ? sub.start_episode : 1;
      const airedMax = detail?.aired_max || work.airedMax || 0;
      const embyCount = detail?.emby_ep_count ?? work.embyEpCount ?? 0;
      eps = Array.from({length: Math.max(0, total - startEp + 1)}, (_, i) => {
        const n = startEp + i;
        return {
          number: n,
          aired: airedMax > 0 && n <= airedMax,
          downloaded: n < startEp + downloaded,
          emby: embyOn && embyCount > 0 && n < startEp + embyCount,
        };
      });
    }

    // Single source of truth: Emby library when Emby is connected, otherwise MP.
    const isEpDone = (e) => (embyOn ? Boolean(e.emby) : Boolean(e.downloaded));
    const isEpMissing = (e) => !isEpDone(e) && (Boolean(e.aired) || (embyOn && Boolean(e.downloaded)));

    const doneCount = eps.length > 0
      ? eps.filter(isEpDone).length
      : (embyOn ? (detail?.emby_ep_count ?? work.embyEpCount ?? 0) : downloaded);
    const missingCount = eps.length > 0
      ? eps.filter(isEpMissing).length
      : (embyOn ? Math.max(detail?.emby_aired_lack ?? work.embyAiredLack ?? 0, airedLack) : airedLack);
    const upcomingCount = eps.length > 0
      ? eps.filter((e) => !isEpDone(e) && !isEpMissing(e)).length
      : Math.max(0, totalLack - missingCount);
    const denom = reliableTotal ? total : Math.max(1, doneCount + missingCount);
    const pct = reliableTotal ? Math.min(100, Math.round((doneCount / denom) * 100)) : 0;

    const head = document.createElement('div');
    head.className = 'mp-prog-head';
    const leftTitle = document.createElement('span');
    leftTitle.className = 'mp-prog-title';
    leftTitle.textContent = embyOn ? '入库进度' : '更新进度';
    const rightSummary = document.createElement('span');
    rightSummary.className = 'mp-prog-fraction';
    rightSummary.textContent = reliableTotal ? `${doneCount} / ${total} 集 · ${pct}%` : `${embyOn ? '已入库' : '已下'} ${doneCount} 集 · 总集数待定`;
    head.append(leftTitle, rightSummary);

    const statsRow = document.createElement('div');
    statsRow.className = 'mp-stat-row';
    const sDone = document.createElement('span');
    sDone.className = 'mp-stat-pill is-done';
    sDone.textContent = `${embyOn ? '已入库' : '已下'} ${doneCount}`;
    statsRow.append(sDone);
    if (missingCount > 0) {
      const sMiss = document.createElement('span');
      sMiss.className = 'mp-stat-pill is-missing';
      sMiss.textContent = `缺 ${missingCount} 集`;
      statsRow.append(sMiss);
    }
    const remainingCount = upcomingCount > 0 ? upcomingCount : (missingCount === 0 ? totalLack : 0);
    if (reliableTotal && remainingCount > 0) {
      const sUp = document.createElement('span');
      sUp.className = 'mp-stat-pill is-muted';
      sUp.textContent = `待播 ${remainingCount} 集`;
      statsRow.append(sUp);
    }
    if (detail?.next_air_label) {
      const sNext = document.createElement('span');
      sNext.className = 'mp-stat-pill is-muted';
      sNext.textContent = detail.next_air_label;
      statsRow.append(sNext);
    }

    const bar = document.createElement('div');
    bar.className = 'mp-prog-bar';
    const segDone = document.createElement('span');
    segDone.className = 'mp-prog-seg is-done';
    segDone.style.width = `${Math.min(100, (doneCount / denom) * 100)}%`;
    const segMiss = document.createElement('span');
    segMiss.className = 'mp-prog-seg is-missing';
    segMiss.style.width = `${Math.min(100, (missingCount / denom) * 100)}%`;
    bar.append(segDone, segMiss);

    mpModalProgressCard.append(head, statsRow, bar);

    if (eps.length > 0) {
      const subId = Number(sub?.id || work.mpSubId || 0);
      const hasDetail = Boolean(detail);
      if (mpProgressViewState.subId !== subId || (hasDetail && !mpProgressViewState.hasDetail)) {
        mpProgressViewState = {subId, pageIdx: -1, missingOnly: false, highlightEp: 0, hasDetail};
      }
      const missingEps = eps.filter(isEpMissing);
      if (missingEps.length === 0) {
        mpProgressViewState.missingOnly = false;
      }

      const epSection = document.createElement('div');
      epSection.className = 'mp-ep-section';
      mpModalProgressCard.append(epSection);

      function renderEpisodeGrid() {
        epSection.replaceChildren();
        const sourceEps = mpProgressViewState.missingOnly ? missingEps : eps;
        const ranges = [];
        for (let i = 0; i < sourceEps.length; i += MP_EP_PAGE_SIZE) {
          const slice = sourceEps.slice(i, i + MP_EP_PAGE_SIZE);
          ranges.push({
            startIdx: i,
            endIdx: i + slice.length,
            firstNum: slice[0].number,
            lastNum: slice[slice.length - 1].number,
            missingCount: slice.filter(isEpMissing).length,
          });
        }

        if (mpProgressViewState.pageIdx < 0 && sourceEps.length > 0) {
          let focusIdx = -1;
          for (let i = sourceEps.length - 1; i >= 0; i--) {
            if (sourceEps[i].aired && !sourceEps[i].downloaded) {
              focusIdx = i;
              break;
            }
          }
          if (focusIdx < 0) {
            for (let i = sourceEps.length - 1; i >= 0; i--) {
              if (sourceEps[i].downloaded || sourceEps[i].emby || sourceEps[i].aired) {
                focusIdx = i;
                break;
              }
            }
          }
          if (focusIdx < 0) focusIdx = 0;
          mpProgressViewState.pageIdx = Math.floor(focusIdx / MP_EP_PAGE_SIZE);
        }

        const maxPageIdx = Math.max(0, ranges.length - 1);
        if (mpProgressViewState.pageIdx < 0) mpProgressViewState.pageIdx = 0;
        if (mpProgressViewState.pageIdx > maxPageIdx) mpProgressViewState.pageIdx = maxPageIdx;

        const currRange = ranges[mpProgressViewState.pageIdx];
        const pageEps = currRange ? sourceEps.slice(currRange.startIdx, currRange.endIdx) : [];

        if (eps.length > MP_EP_PAGE_SIZE) {
          const pager = document.createElement('div');
          pager.className = 'mp-ep-pager';

          const nav = document.createElement('div');
          nav.className = 'mp-ep-pager-nav';

          if (!mpProgressViewState.missingOnly && ranges.length <= 4) {
            const tabs = document.createElement('div');
            tabs.className = 'mp-ep-range-tabs';
            ranges.forEach((rg, idx) => {
              const btn = document.createElement('button');
              btn.type = 'button';
              btn.className = 'mp-ep-range-btn';
              btn.setAttribute('aria-pressed', String(idx === mpProgressViewState.pageIdx));
              btn.textContent = `${rg.firstNum}–${rg.lastNum}`;
              if (rg.missingCount > 0) {
                const dot = document.createElement('span');
                dot.className = 'gap-dot';
                dot.title = `该区间有 ${rg.missingCount} 集缺失`;
                btn.append(dot);
              }
              btn.addEventListener('click', () => {
                mpProgressViewState.pageIdx = idx;
                mpProgressViewState.highlightEp = 0;
                renderEpisodeGrid();
              });
              tabs.append(btn);
            });
            nav.append(tabs);
          } else if (ranges.length > 1) {
            const prevBtn = document.createElement('button');
            prevBtn.type = 'button';
            prevBtn.className = 'mp-ep-nav-btn';
            prevBtn.textContent = '‹';
            prevBtn.setAttribute('aria-label', '上一区间');
            prevBtn.disabled = mpProgressViewState.pageIdx <= 0;
            prevBtn.addEventListener('click', () => {
              if (mpProgressViewState.pageIdx > 0) {
                mpProgressViewState.pageIdx -= 1;
                mpProgressViewState.highlightEp = 0;
                renderEpisodeGrid();
              }
            });

            const rangeSelect = document.createElement('select');
            rangeSelect.className = 'mp-ep-range-select';
            rangeSelect.setAttribute('aria-label', '选择集数区间');
            ranges.forEach((rg, idx) => {
              const opt = document.createElement('option');
              opt.value = String(idx);
              opt.textContent = !mpProgressViewState.missingOnly && rg.missingCount > 0
                ? `${rg.firstNum}–${rg.lastNum} 集 · 缺 ${rg.missingCount}`
                : `${rg.firstNum}–${rg.lastNum} 集`;
              rangeSelect.append(opt);
            });
            rangeSelect.value = String(mpProgressViewState.pageIdx);
            rangeSelect.addEventListener('change', () => {
              mpProgressViewState.pageIdx = Number(rangeSelect.value) || 0;
              mpProgressViewState.highlightEp = 0;
              renderEpisodeGrid();
            });

            const nextBtn = document.createElement('button');
            nextBtn.type = 'button';
            nextBtn.className = 'mp-ep-nav-btn';
            nextBtn.textContent = '›';
            nextBtn.setAttribute('aria-label', '下一区间');
            nextBtn.disabled = mpProgressViewState.pageIdx >= maxPageIdx;
            nextBtn.addEventListener('click', () => {
              if (mpProgressViewState.pageIdx < maxPageIdx) {
                mpProgressViewState.pageIdx += 1;
                mpProgressViewState.highlightEp = 0;
                renderEpisodeGrid();
              }
            });

            nav.append(prevBtn, rangeSelect, nextBtn);
          } else if (mpProgressViewState.missingOnly) {
            const countNote = document.createElement('span');
            countNote.className = 'mp-ep-pager-summary';
            countNote.textContent = `共 ${sourceEps.length} 集缺集`;
            nav.append(countNote);
          }

          const tools = document.createElement('div');
          tools.className = 'mp-ep-pager-tools';

          if (missingEps.length > 0) {
            const missToggle = document.createElement('button');
            missToggle.type = 'button';
            missToggle.className = 'mp-ep-pager-chip';
            missToggle.setAttribute('aria-pressed', String(mpProgressViewState.missingOnly));
            missToggle.textContent = `缺集 ${missingEps.length}`;
            missToggle.addEventListener('click', () => {
              mpProgressViewState.missingOnly = !mpProgressViewState.missingOnly;
              mpProgressViewState.pageIdx = 0;
              mpProgressViewState.highlightEp = 0;
              renderEpisodeGrid();
            });
            tools.append(missToggle);
          }

          if (!mpProgressViewState.missingOnly) {
            const jumpForm = document.createElement('form');
            jumpForm.className = 'mp-ep-jump-form';
            const jumpInput = document.createElement('input');
            jumpInput.type = 'number';
            jumpInput.inputMode = 'numeric';
            jumpInput.className = 'mp-ep-jump-input';
            jumpInput.placeholder = '跳集';
            jumpInput.min = '1';
            jumpInput.setAttribute('aria-label', '输入集号快速跳转');
            jumpForm.append(jumpInput);
            jumpForm.addEventListener('submit', (ev) => {
              ev.preventDefault();
              const rawNum = Number(jumpInput.value.trim());
              if (!Number.isInteger(rawNum) || rawNum <= 0) return;
              let targetIdx = eps.findIndex((x) => x.number === rawNum);
              let outOfRange = false;
              if (targetIdx < 0) {
                outOfRange = true;
                if (rawNum < eps[0].number) targetIdx = 0;
                else if (rawNum > eps[eps.length - 1].number) targetIdx = eps.length - 1;
                else {
                  targetIdx = eps.findIndex((x) => x.number >= rawNum);
                  if (targetIdx < 0) targetIdx = eps.length - 1;
                }
              }
              const targetEp = eps[targetIdx];
              if (!targetEp) return;
              if (outOfRange) {
                showToast(`未找到第 ${rawNum} 集，已定位至第 ${targetEp.number} 集`);
              }
              mpProgressViewState.pageIdx = Math.floor(targetIdx / MP_EP_PAGE_SIZE);
              mpProgressViewState.highlightEp = targetEp.number;
              renderEpisodeGrid();
              const hitCell = epSection.querySelector(`.mp-ep-cell[data-ep="${targetEp.number}"]`);
              hitCell?.scrollIntoView({block: 'nearest', inline: 'nearest'});
              hitCell?.focus({preventScroll: true});
            });
            tools.append(jumpForm);
          }

          pager.append(nav, tools);
          epSection.append(pager);
        }

        const maxVisibleNum = pageEps.reduce((acc, e) => Math.max(acc, Number(e.number || 0)), 0);
        const matrix = document.createElement('div');
        matrix.className = maxVisibleNum >= 1000
          ? 'mp-ep-matrix is-wide-4'
          : maxVisibleNum >= 100
            ? 'mp-ep-matrix is-wide-3'
            : 'mp-ep-matrix';

        for (const ep of pageEps) {
          const cell = document.createElement('button');
          cell.type = 'button';
          cell.dataset.ep = String(ep.number);
          const done = isEpDone(ep);
          const missing = isEpMissing(ep);
          const cellState = done ? 'is-done' : missing ? 'is-missing' : 'is-upcoming';
          const isJumpHit = mpProgressViewState.highlightEp > 0 && ep.number === mpProgressViewState.highlightEp;
          cell.className = 'mp-ep-cell ' + cellState + (isJumpHit ? ' is-jump-hit' : '');
          cell.append(document.createTextNode(String(ep.number).padStart(2, '0')));
          if (missing) {
            const alertDot = document.createElement('span');
            alertDot.className = 'mp-ep-alert-dot is-missing';
            alertDot.setAttribute('aria-hidden', 'true');
            cell.append(alertDot);
          }
          let statusDesc = done ? (embyOn ? '已入库' : '已下载') : missing ? '缺集' : '待播';
          if (embyOn && missing && ep.downloaded) {
            statusDesc = '缺集（MP 已下，Emby 未入库）';
          } else if (embyOn && done) {
            const specs = [ep.emby_resolution, ep.emby_zh_sub ? '中字' : ''].filter(Boolean);
            if (specs.length > 0) statusDesc += ` (${specs.join(' · ')})`;
          }
          cell.title = `第 ${ep.number} 集${ep.air_date ? ` (${ep.air_date})` : ''} · ${statusDesc} · 点击检索下载`;
          cell.addEventListener('click', () => {
            void openMPEpisodeSearchModal(work, detail, ep);
          });
          matrix.append(cell);
        }

        const legend = document.createElement('div');
        legend.className = 'mp-ep-legend';
        legend.innerHTML = `<span><i class="dot is-done"></i>${embyOn ? '已入库' : '已下载'}</span><span><i class="dot is-missing"></i>缺集</span><span><i class="dot is-upcoming"></i>待播</span><small>点击集号单集检索下载</small>`;
        epSection.append(matrix, legend);
      }

      renderEpisodeGrid();
    }
  }

  function formatTorrentBytes(bytes) {
    const n = Number(bytes || 0);
    if (!n || n <= 0) return '';
    if (n >= 1024 * 1024 * 1024) return `${(n / (1024 * 1024 * 1024)).toFixed(2)} GB`;
    if (n >= 1024 * 1024) return `${Math.round(n / (1024 * 1024))} MB`;
    return `${Math.round(n / 1024)} KB`;
  }

  function renderMPEpSearchMessage(kind, text) {
    if (!mpEpSearchBody) return;
    mpEpSearchBody.replaceChildren();
    const box = document.createElement('div');
    box.className = 'mp-ep-search-state ' + kind;
    box.textContent = text;
    mpEpSearchBody.append(box);
  }

  function getSavedMPSites() {
    try {
      const raw = JSON.parse(localStorage.getItem(MP_SITES_STORAGE_KEY) || '[]');
      if (Array.isArray(raw)) {
        return raw.map((n) => Number(n)).filter((n) => Number.isInteger(n) && n > 0);
      }
    } catch {
      // ignore storage errors
    }
    return [];
  }

  function saveSelectedMPSites(ids) {
    try {
      localStorage.setItem(MP_SITES_STORAGE_KEY, JSON.stringify(ids || []));
    } catch {
      // ignore storage errors
    }
  }

  const MP_MAX_SEARCH_SITES = 5;

  function renderMPEpSitesBar() {
    if (!mpEpSitesList) return;
    mpEpSitesList.replaceChildren();
    const sites = Array.isArray(mpSitesCache) ? mpSitesCache : [];
    const selected = mpEpSearchState.selectedSites || [];

    if (sites.length === 0) {
      const hint = document.createElement('span');
      hint.className = 'mp-sites-hint';
      hint.textContent = '正在加载站点列表…';
      mpEpSitesList.append(hint);
      return;
    }

    for (const site of sites) {
      const btn = document.createElement('button');
      btn.type = 'button';
      btn.className = 'mp-filter-chip';
      btn.textContent = site.name;
      btn.dataset.siteId = String(site.id);
      const isActive = selected.includes(site.id);
      btn.setAttribute('aria-pressed', String(isActive));
      btn.addEventListener('click', () => {
        const next = new Set(mpEpSearchState.selectedSites);
        if (next.has(site.id)) {
          next.delete(site.id);
        } else {
          if (next.size >= MP_MAX_SEARCH_SITES) {
            showToast(`为避免远程主机负载过高，单次最多选择 ${MP_MAX_SEARCH_SITES} 个站点`);
            return;
          }
          next.add(site.id);
        }
        mpEpSearchState.selectedSites = Array.from(next);
        renderMPEpSitesBar();
      });
      mpEpSitesList.append(btn);
    }
  }

  async function loadMPSites() {
    if (Array.isArray(mpSitesCache)) {
      renderMPEpSitesBar();
      return;
    }
    renderMPEpSitesBar();
    try {
      const resp = await fetch('/api/mp/sites', {cache: 'no-store'});
      const data = await resp.json().catch(() => ({}));
      if (resp.ok && data.ok !== false && Array.isArray(data.sites)) {
        mpSitesCache = data.sites;
        const validSet = new Set(mpSitesCache.map((s) => s.id));
        mpEpSearchState.selectedSites = (mpEpSearchState.selectedSites || []).filter((id) => validSet.has(id));
        renderMPEpSitesBar();
      }
    } catch {
      // leave empty until user retries
    }
  }

  function updateMPEpSearchHeaderSub() {
    if (!mpEpSearchSub) return;
    const {ep} = mpEpSearchState;
    if (!ep) return;
    const subParts = [];
    if (ep.air_date) subParts.push(ep.air_date);
    if (isEmbyConfigured()) subParts.push(ep.emby ? 'Emby 已入库' : 'Emby 未入库');
    if (typeof ep.downloaded === 'boolean') subParts.push(ep.downloaded ? 'MP 已下' : 'MP 未下');
    mpEpSearchSub.textContent = subParts.join(' · ');
  }

  function renderMPEpHistoryBox() {
    if (!mpEpHistoryBox) return;
    mpEpHistoryBox.replaceChildren();
    const records = mpEpSearchState.history || [];
    const {work, detail, ep} = mpEpSearchState;
    const embyOn = isEmbyConfigured();
    if (records.length === 0) {
      mpEpHistoryBox.hidden = true;
      return;
    }

    const isMismatch = embyOn && ep && !ep.emby;
    mpEpHistoryBox.className = 'mp-ep-history-box ' + (isMismatch ? 'is-warn' : 'is-info');
    mpEpHistoryBox.hidden = false;

    const first = records[0];
    const destTip = [first?.mode, first?.dest, first?.date].filter(Boolean).join(' · ');

    const left = document.createElement('div');
    left.className = 'mp-ep-history-left';

    const statusTag = document.createElement('span');
    statusTag.className = 'mp-ep-history-msg';
    statusTag.textContent = isMismatch ? 'MP 已整理 · Emby 未入库' : `MP 已整理 (${records.length})`;
    if (destTip) statusTag.title = destTip;
    left.append(statusTag);

    const clearLabel = document.createElement('label');
    clearLabel.className = 'mp-ep-history-chk';
    const clearChk = document.createElement('input');
    clearChk.type = 'checkbox';
    clearChk.id = 'mp-ep-clear-history';
    clearChk.checked = Boolean(mpEpSearchState.clearHistory);
    const clearSpan = document.createElement('span');
    clearSpan.textContent = '重下前清旧记录';
    clearLabel.title = '清除 MP 整理记录以允许重新整理（不删做种源文件）';
    clearLabel.append(clearChk, clearSpan);

    const destLabel = document.createElement('label');
    destLabel.className = 'mp-ep-history-chk';
    destLabel.hidden = !clearChk.checked;
    const destChk = document.createElement('input');
    destChk.type = 'checkbox';
    destChk.id = 'mp-ep-delete-dest';
    destChk.checked = Boolean(mpEpSearchState.deleteDest);
    const destSpan = document.createElement('span');
    destSpan.textContent = '删旧目标文件';
    destLabel.append(destChk, destSpan);

    clearChk.addEventListener('change', () => {
      mpEpSearchState.clearHistory = clearChk.checked;
      destLabel.hidden = !clearChk.checked;
      if (!clearChk.checked) {
        destChk.checked = false;
        mpEpSearchState.deleteDest = false;
      }
    });
    destChk.addEventListener('change', () => {
      mpEpSearchState.deleteDest = destChk.checked;
    });

    left.append(clearLabel, destLabel);

    const acts = document.createElement('div');
    acts.className = 'mp-ep-history-acts';

    const clearOnlyBtn = document.createElement('button');
    clearOnlyBtn.type = 'button';
    clearOnlyBtn.className = 'mp-inline-edit-btn';
    clearOnlyBtn.textContent = '清记录';
    clearOnlyBtn.addEventListener('click', async () => {
      const sub = detail?.subscription || {};
      const season = Number(sub.season || work?.season || 1) || 1;
      const delDest = Boolean(mpEpSearchState.deleteDest);
      const confirmed = await confirmAction({
        title: '确认清除该集 MP 整理记录？',
        message: delDest
          ? `将删除该集 ${records.length} 条 MP 整理记录，并删除已整理目标文件（保留做种源文件），之后重新下载才会触发整理。`
          : `将清除该集 ${records.length} 条 MP 整理记录（保留源文件与目标文件），之后重新下载可重新进入整理流程。`,
        confirmText: '确认清除',
        danger: delDest,
      });
      if (!confirmed) return;
      clearOnlyBtn.disabled = true;
      clearOnlyBtn.textContent = '清除中…';
      try {
        const res = await callMPAPI('/api/mp/episode/clear-history', {
          sub_id: Number(sub.id || work?.mpSubId || 0),
          tmdbid: Number(sub.tmdbid || detail?.tmdb_id || work?.tmdbId || 0),
          media_source: sub.media_source || '',
          media_id: sub.mediaid || '',
          title: sub.name || work?.title || '',
          season,
          episode: Number(ep?.number || 0),
          history_ids: records.map((r) => r.id).filter((id) => id > 0),
          delete_dest: delDest,
        });
        showToast(res.cleared > 0 ? `已清除 ${res.cleared} 条旧整理记录` : '已清除旧整理记录');
        await loadMPEpisodeHistory();
      } catch (err) {
        showToast(err.message || '清除整理记录失败');
        clearOnlyBtn.disabled = false;
        clearOnlyBtn.textContent = '清记录';
      }
    });
    acts.append(clearOnlyBtn);

    if (embyOn) {
      const embyRefreshBtn = document.createElement('button');
      embyRefreshBtn.type = 'button';
      embyRefreshBtn.className = 'mp-inline-edit-btn';
      embyRefreshBtn.textContent = '扫 Emby';
      embyRefreshBtn.title = '通知 Emby 重新扫描媒体库';
      embyRefreshBtn.addEventListener('click', async () => {
        const subId = Number(detail?.subscription?.id || work?.mpSubId || 0);
        embyRefreshBtn.disabled = true;
        embyRefreshBtn.textContent = '扫描中…';
        try {
          await callMPAPI('/api/emby/refresh', {item_id: detail?.emby_item_id || ''});
          if (subId > 0) {
            const resp = await fetch('/api/mp/subscribe/detail?id=' + encodeURIComponent(subId), {cache: 'no-store'});
            const refreshed = await resp.json().catch(() => ({}));
            if (resp.ok && refreshed.ok !== false) {
              mpCurrentDetail = refreshed;
              mpEpSearchState.detail = refreshed;
              const matchEp = (refreshed.episodes || []).find((x) => x.number === ep?.number);
              if (matchEp) mpEpSearchState.ep = matchEp;
              renderMPProgressCard(work, refreshed);
              updateMPEpSearchHeaderSub();
              renderMPEpHistoryBox();
            }
          }
          showToast('已触发 Emby 扫描并刷新状态');
        } catch (err) {
          showToast(err.message || 'Emby 刷新失败');
        } finally {
          embyRefreshBtn.disabled = false;
          embyRefreshBtn.textContent = '扫 Emby';
        }
      });
      acts.append(embyRefreshBtn);
    }

    mpEpHistoryBox.append(left, acts);
  }

  async function loadMPEpisodeHistory() {
    const {work, detail, ep} = mpEpSearchState;
    if (!work || !ep) return;

    mpEpHistoryController?.abort();
    const controller = mpEpHistoryController = new AbortController();

    const sub = detail?.subscription || {};
    const season = Number(sub.season || work.season || 1) || 1;
    const qs = new URLSearchParams({
      sub_id: String(Number(sub.id || work.mpSubId || 0)),
      tmdbid: String(Number(sub.tmdbid || detail?.tmdb_id || work.tmdbId || 0)),
      media_source: sub.media_source || '',
      media_id: sub.mediaid || '',
      title: sub.name || work.title || '',
      season: String(season),
      episode: String(Number(ep.number || 0)),
    });
    try {
      const resp = await fetch('/api/mp/episode/history?' + qs.toString(), {
        signal: controller.signal,
        cache: 'no-store',
      });
      const data = await resp.json().catch(() => ({}));
      if (controller.signal.aborted) return;
      const records = Array.isArray(data.records) ? data.records : [];
      mpEpSearchState.history = records;
      const isMismatch = isEmbyConfigured() && !ep.emby;
      mpEpSearchState.clearHistory = records.length > 0 && isMismatch;
      mpEpSearchState.deleteDest = false;
      renderMPEpHistoryBox();
    } catch (err) {
      if (err && err.name === 'AbortError') return;
      mpEpSearchState.history = [];
      renderMPEpHistoryBox();
    }
  }

  const MP_RES_ORDER = ['4K (2160p)', '1080p', '720p', 'SD'];
  const MP_QUAL_ORDER = ['WEB-DL', 'BluRay', 'Remux', 'UHD', 'HDTV', '杜比视界', 'HDR', 'H265', 'H264'];

  function normalizeTorrentRes(item) {
    const raw = (item.resolution || '').trim();
    const low = `${raw} ${item.title || ''}`.toLowerCase();
    if (raw === '2160p' || /\b(2160p|4k|uhd)\b/i.test(low)) return '4K (2160p)';
    if (/\b1080[pi]\b/i.test(low)) return '1080p';
    if (/\b720[pi]\b/i.test(low)) return '720p';
    return raw || '未知分辨率';
  }

  function extractTorrentQualities(item) {
    const text = `${item.resource_type || ''} ${item.edition || ''} ${item.resource_effect || ''} ${item.video_encode || ''} ${item.title || ''}`;
    const out = [];
    if (/web[-\s.]?(dl|rip)/i.test(text)) out.push('WEB-DL');
    if (/blu[-\s.]?ray/i.test(text)) out.push('BluRay');
    if (/remux/i.test(text)) out.push('Remux');
    if (/\buhd\b|ultrahd/i.test(text)) out.push('UHD');
    if (/hdtv/i.test(text)) out.push('HDTV');
    if (/dolby[\s.]*vision|\bdovi\b|\bdv\b/i.test(text)) out.push('杜比视界');
    if (/\bhdr(10\+?)?\b/i.test(text)) out.push('HDR');
    if (/[hx]\.?265|hevc/i.test(text)) out.push('H265');
    if (/[hx]\.?264|avc/i.test(text)) out.push('H264');
    return out;
  }

  function populateMPEpFilterSelects() {
    const all = mpEpSearchState.results || [];
    const resCounts = new Map();
    const qualCounts = new Map();
    const siteCounts = new Map();

    for (const r of all) {
      const resKey = normalizeTorrentRes(r);
      resCounts.set(resKey, (resCounts.get(resKey) || 0) + 1);
      for (const q of extractTorrentQualities(r)) {
        qualCounts.set(q, (qualCounts.get(q) || 0) + 1);
      }
      const sName = (r.site_name || '').trim();
      if (sName) siteCounts.set(sName, (siteCounts.get(sName) || 0) + 1);
    }

    if (mpEpResSelect) {
      if (mpEpSearchState.resFilter !== 'all' && !resCounts.has(mpEpSearchState.resFilter)) {
        mpEpSearchState.resFilter = 'all';
      }
      mpEpResSelect.replaceChildren();
      const defOpt = document.createElement('option');
      defOpt.value = 'all';
      defOpt.textContent = '全部分辨率';
      mpEpResSelect.append(defOpt);
      const keys = Array.from(resCounts.keys()).sort((a, b) => {
        const ia = MP_RES_ORDER.indexOf(a);
        const ib = MP_RES_ORDER.indexOf(b);
        if (ia !== -1 || ib !== -1) return (ia === -1 ? 99 : ia) - (ib === -1 ? 99 : ib);
        return a.localeCompare(b);
      });
      for (const k of keys) {
        const opt = document.createElement('option');
        opt.value = k;
        opt.textContent = `${k} (${resCounts.get(k)})`;
        mpEpResSelect.append(opt);
      }
      mpEpResSelect.value = mpEpSearchState.resFilter;
    }

    if (mpEpQualSelect) {
      if (mpEpSearchState.qualFilter !== 'all' && !qualCounts.has(mpEpSearchState.qualFilter)) {
        mpEpSearchState.qualFilter = 'all';
      }
      mpEpQualSelect.replaceChildren();
      const defOpt = document.createElement('option');
      defOpt.value = 'all';
      defOpt.textContent = '全部质量';
      mpEpQualSelect.append(defOpt);
      const keys = Array.from(qualCounts.keys()).sort((a, b) => {
        const ia = MP_QUAL_ORDER.indexOf(a);
        const ib = MP_QUAL_ORDER.indexOf(b);
        if (ia !== -1 || ib !== -1) return (ia === -1 ? 99 : ia) - (ib === -1 ? 99 : ib);
        return a.localeCompare(b);
      });
      for (const k of keys) {
        const opt = document.createElement('option');
        opt.value = k;
        opt.textContent = `${k} (${qualCounts.get(k)})`;
        mpEpQualSelect.append(opt);
      }
      mpEpQualSelect.value = mpEpSearchState.qualFilter;
    }

    if (mpEpSiteSelect) {
      const sites = Array.from(siteCounts.keys());
      if (mpEpSearchState.siteFilter !== 'all' && !siteCounts.has(mpEpSearchState.siteFilter)) {
        mpEpSearchState.siteFilter = 'all';
      }
      mpEpSiteSelect.hidden = sites.length <= 1;
      mpEpSiteSelect.replaceChildren();
      const defOpt = document.createElement('option');
      defOpt.value = 'all';
      defOpt.textContent = '全部站点';
      mpEpSiteSelect.append(defOpt);
      for (const sName of sites) {
        const opt = document.createElement('option');
        opt.value = sName;
        opt.textContent = `${sName} (${siteCounts.get(sName)})`;
        mpEpSiteSelect.append(opt);
      }
      mpEpSiteSelect.value = mpEpSearchState.siteFilter;
    }
  }

  function renderMPEpSearchResults() {
    if (!mpEpSearchBody) return;
    const all = mpEpSearchState.results || [];
    populateMPEpFilterSelects();

    const exactOnly = Boolean(mpEpSearchState.exactOnly);
    const freeOnly = Boolean(mpEpSearchState.freeOnly);
    const resFilter = mpEpSearchState.resFilter || 'all';
    const qualFilter = mpEpSearchState.qualFilter || 'all';
    const siteFilter = mpEpSearchState.siteFilter || 'all';
    const kw = (mpEpSearchState.keyword || '').trim().toLowerCase();

    let shown = all.filter((r) => {
      if (exactOnly && !r.exact_episode) return false;
      if (freeOnly && !r.free) return false;
      if (resFilter !== 'all' && normalizeTorrentRes(r) !== resFilter) return false;
      if (qualFilter !== 'all' && !extractTorrentQualities(r).includes(qualFilter)) return false;
      if (siteFilter !== 'all' && (r.site_name || '') !== siteFilter) return false;
      if (kw) {
        const hay = `${r.title || ''} ${r.description || ''} ${r.edition || ''} ${r.resource_type || ''} ${r.video_encode || ''} ${r.team || ''} ${r.site_name || ''}`.toLowerCase();
        if (!hay.includes(kw)) return false;
      }
      return true;
    });

    const sortMode = mpEpSearchState.sort || 'default';
    if (sortMode !== 'default') {
      shown = shown.slice().sort((a, b) => {
        if (sortMode === 'seeders') return (b.seeders || 0) - (a.seeders || 0) || a._idx - b._idx;
        if (sortMode === 'size_desc') return (b.size_bytes || 0) - (a.size_bytes || 0) || a._idx - b._idx;
        if (sortMode === 'size_asc') return (a.size_bytes || 0) - (b.size_bytes || 0) || a._idx - b._idx;
        if (sortMode === 'newest') return String(b.pubdate || '').localeCompare(String(a.pubdate || '')) || a._idx - b._idx;
        return a._idx - b._idx;
      });
    }

    if (mpEpExactToggle) mpEpExactToggle.setAttribute('aria-pressed', String(exactOnly));
    if (mpEpFreeToggle) mpEpFreeToggle.setAttribute('aria-pressed', String(freeOnly));
    if (mpEpSearchBar) mpEpSearchBar.hidden = all.length === 0;
    if (mpEpSearchCount) mpEpSearchCount.textContent = `${shown.length}/${all.length}`;

    if (all.length === 0) {
      renderMPEpSearchMessage('is-empty', '未在所选站点检索到该集资源，可调整站点后重搜。');
      return;
    }
    if (shown.length === 0) {
      renderMPEpSearchMessage('is-empty', '没有符合当前筛选条件的种子。');
      return;
    }

    mpEpSearchBody.replaceChildren();
    const list = document.createElement('div');
    list.className = 'mp-ep-torrent-list';

    for (const item of shown) {
      const row = document.createElement('div');
      row.className = 'mp-torrent-item';

      const main = document.createElement('div');
      main.className = 'mp-torrent-main';

      const tags = document.createElement('div');
      tags.className = 'mp-torrent-tags';
      if (item.site_name) {
        const sTag = document.createElement('span');
        sTag.className = 'mp-torrent-tag is-site';
        sTag.textContent = item.site_name;
        tags.append(sTag);
      }
      const epTag = document.createElement('span');
      epTag.className = 'mp-torrent-tag ' + (item.exact_episode ? 'is-exact' : '');
      epTag.textContent = item.exact_episode ? '单集' : (item.season_episode || '多集');
      tags.append(epTag);

      if (item.free) {
        const fTag = document.createElement('span');
        fTag.className = 'mp-torrent-tag is-free';
        fTag.textContent = '免费';
        tags.append(fTag);
      }
      if (item.resolution) {
        const rTag = document.createElement('span');
        rTag.className = 'mp-torrent-tag';
        rTag.textContent = item.resolution;
        tags.append(rTag);
      }
      if (item.edition) {
        const eTag = document.createElement('span');
        eTag.className = 'mp-torrent-tag';
        eTag.textContent = item.edition;
        tags.append(eTag);
      }

      const titleEl = document.createElement('div');
      titleEl.className = 'mp-torrent-title';
      titleEl.textContent = item.title || '未命名种子';
      titleEl.title = item.title || '';

      main.append(tags, titleEl);

      if (item.description) {
        const descEl = document.createElement('div');
        descEl.className = 'mp-torrent-desc';
        descEl.textContent = item.description;
        descEl.title = item.description;
        main.append(descEl);
      }

      const metaEl = document.createElement('div');
      metaEl.className = 'mp-torrent-meta';
      const metaParts = [];
      const sizeStr = formatTorrentBytes(item.size_bytes);
      if (sizeStr) metaParts.push(sizeStr);
      metaParts.push(`↑ ${item.seeders ?? 0}`);
      if (item.peers > 0) metaParts.push(`↓ ${item.peers}`);
      if (item.pubdate) metaParts.push(item.pubdate);
      metaEl.textContent = metaParts.join(' · ');
      main.append(metaEl);

      const act = document.createElement('div');
      act.className = 'mp-torrent-act';
      const dlBtn = document.createElement('button');
      dlBtn.type = 'button';
      dlBtn.className = 'btn btn--primary btn--sm mp-torrent-dl-btn';
      const alreadyPushed = mpEpSearchState.pushed.has(item._idx);
      dlBtn.disabled = alreadyPushed;
      dlBtn.textContent = alreadyPushed ? '已推送' : '下载';
      dlBtn.addEventListener('click', async () => {
        const hasHist = (mpEpSearchState.history || []).length > 0;
        const doClear = Boolean(hasHist && mpEpSearchState.clearHistory);
        const doDelDest = Boolean(doClear && mpEpSearchState.deleteDest);
        let clearNote = '';
        if (doClear) {
          clearNote = doDelDest
            ? '\n将先清除该集 MP 旧整理记录并删除旧目标文件（保留源文件）。'
            : '\n将先清除该集 MP 旧整理记录（保留源文件），确保下载后重新整理入库。';
        }
        const confirmed = await confirmAction({
          title: '确认推送单集下载？',
          message: `将把以下资源推送给 MoviePilot 下载：\n${item.title}${item.site_name ? `\n站点：${item.site_name}` : ''}${clearNote}`,
          confirmText: '推送下载',
          danger: doDelDest,
        });
        if (!confirmed) return;
        dlBtn.disabled = true;
        dlBtn.textContent = '推送中…';
        try {
          const data = await callMPAPI('/api/mp/episode/download', {
            token: mpEpSearchState.token,
            index: item._idx,
            save_path: mpEpSearchState.savePath || '',
            clear_history: doClear,
            delete_dest: doDelDest,
          });
          mpEpSearchState.pushed.add(item._idx);
          dlBtn.textContent = '已推送';
          if (data.cleared > 0) {
            void loadMPEpisodeHistory();
            showToast(`已清除 ${data.cleared} 条旧整理记录并推送下载`);
          } else {
            showToast(data.message || '已推送下载到 MoviePilot');
          }
        } catch (err) {
          dlBtn.disabled = false;
          dlBtn.textContent = '下载';
          showToast(err.message || '推送下载失败');
        }
      });
      act.append(dlBtn);

      row.append(main, act);
      list.append(row);
    }

    mpEpSearchBody.append(list);
  }

  async function runMPEpisodeSearch() {
    const {work, detail, ep} = mpEpSearchState;
    if (!work || !ep) return;

    mpEpSearchController?.abort();
    const controller = mpEpSearchController = new AbortController();

    const sub = detail?.subscription || {};
    const season = Number(sub.season || work.season || 1) || 1;
    const epNum = Number(ep.number || 0);
    const epTag = `S${String(season).padStart(2, '0')}E${String(epNum).padStart(2, '0')}`;
    const chosenSites = mpEpSearchState.selectedSites || [];
    if (chosenSites.length === 0) {
      renderMPEpSearchMessage('is-error', `请先在上方勾选 1～${MP_MAX_SEARCH_SITES} 个站点再检索（为保护远程主机已禁用全站并发检索）。`);
      showToast(`请先勾选 1～${MP_MAX_SEARCH_SITES} 个站点`);
      return;
    }
    if (chosenSites.length > MP_MAX_SEARCH_SITES) {
      renderMPEpSearchMessage('is-error', `单次最多同时检索 ${MP_MAX_SEARCH_SITES} 个站点，请取消部分站点后重试。`);
      return;
    }

    if (mpEpSearchBar) mpEpSearchBar.hidden = true;
    if (mpEpSearchGo) {
      mpEpSearchGo.disabled = true;
      mpEpSearchGo.textContent = '检索中…';
    }
    const scopeText = `所选 ${chosenSites.length} 站`;
    renderMPEpSearchMessage('is-loading', `正在从${scopeText}检索 ${epTag}…`);

    try {
      const resp = await fetch('/api/mp/episode/search', {
        method: 'POST',
        headers: {
          'Content-Type': 'application/json',
          'X-Juhou-Action': '1',
        },
        body: JSON.stringify({
          sub_id: Number(sub.id || work.mpSubId || 0),
          tmdbid: Number(sub.tmdbid || detail?.tmdb_id || work.tmdbId || 0),
          media_source: sub.media_source || '',
          media_id: sub.mediaid || '',
          title: sub.name || work.title || '',
          season,
          episode: epNum,
          sites: chosenSites,
        }),
        signal: controller.signal,
      });
      const data = await resp.json().catch(() => ({}));
      if (controller.signal.aborted) return;
      if (!resp.ok || data.ok === false) {
        throw new Error(data.error || '单集检索失败');
      }
      mpEpSearchState.searched = true;
      mpEpSearchState.token = data.token || '';
      mpEpSearchState.savePath = data.save_path || sub.save_path || '';
      mpEpSearchState.results = Array.isArray(data.results)
        ? data.results.map((item, idx) => ({...item, _idx: idx}))
        : [];
      mpEpSearchState.pushed = new Set();
      renderMPEpSearchResults();
    } catch (err) {
      if (err && err.name === 'AbortError') return;
      mpEpSearchState.searched = true;
      if (mpEpSearchBar) mpEpSearchBar.hidden = true;
      renderMPEpSearchMessage('is-error', err.message || '单集检索失败');
    } finally {
      if (!controller.signal.aborted && mpEpSearchGo) {
        mpEpSearchGo.disabled = false;
        mpEpSearchGo.textContent = mpEpSearchState.searched ? '重搜' : '检索';
      }
    }
  }

  function openMPEpisodeSearchModal(work, detail, ep) {
    if (!mpEpSearchDialog || !mpEpSearchDialog.showModal) return;
    mpEpSearchController?.abort();
    mpEpHistoryController?.abort();

    const sub = detail?.subscription || {};
    const season = Number(sub.season || work.season || 1) || 1;
    const epNum = Number(ep.number || 0);
    const epTag = `S${String(season).padStart(2, '0')}E${String(epNum).padStart(2, '0')}`;

    mpEpSearchState = {
      work,
      detail,
      ep,
      token: '',
      savePath: sub.save_path || '',
      selectedSites: [],
      history: [],
      clearHistory: false,
      deleteDest: false,
      results: [],
      searched: false,
      exactOnly: false,
      freeOnly: false,
      resFilter: 'all',
      qualFilter: 'all',
      siteFilter: 'all',
      keyword: '',
      sort: 'default',
      pushed: new Set(),
    };

    if (mpEpSearchTitle) {
      mpEpSearchTitle.textContent = `${sub.name || work.title || '剧集'} · ${epTag}`;
    }
    updateMPEpSearchHeaderSub();
    if (mpEpHistoryBox) mpEpHistoryBox.hidden = true;
    if (mpEpSearchBar) mpEpSearchBar.hidden = true;
    if (mpEpKeywordInput) mpEpKeywordInput.value = '';
    if (mpEpSortSelect) mpEpSortSelect.value = 'default';
    if (mpEpExactToggle) mpEpExactToggle.setAttribute('aria-pressed', 'false');
    if (mpEpFreeToggle) mpEpFreeToggle.setAttribute('aria-pressed', 'false');
    if (mpEpSearchGo) {
      mpEpSearchGo.disabled = false;
      mpEpSearchGo.textContent = '检索';
    }
    renderMPEpSearchMessage('is-empty', '选择站点后点击「检索」');

    mpEpSearchDialog.showModal();
    mpEpSearchTitle?.focus({preventScroll: true});
    void loadMPSites();
    void loadMPEpisodeHistory();
  }

  function openWorkEpisodeSearch(work, season, episode) {
    if (!mpEpSearchDialog?.showModal || !work || !Number.isSafeInteger(work.tmdbId) || work.tmdbId < 1 ||
      !Number.isSafeInteger(season) || season < 1 || !Number.isSafeInteger(episode) || episode < 1) return false;
    const mpSubId = Number(work.season) === season ? work.mpSubId : 0;
    openMPEpisodeSearchModal({...work, season, mpSubId}, {emby_item_id: work.embyItemId}, {number: episode, emby: false});
    return true;
  }

  function renderMPPreSubSitesBar() {
    if (!mpPreSubSitesList) return;
    mpPreSubSitesList.replaceChildren();
    const sites = Array.isArray(mpSitesCache) ? mpSitesCache : [];
    const selected = mpPreSubState?.selectedSites || [];

    if (sites.length === 0) {
      const hint = document.createElement('span');
      hint.className = 'mp-sites-hint';
      hint.textContent = '正在加载站点列表…';
      mpPreSubSitesList.append(hint);
      return;
    }

    for (const site of sites) {
      const btn = document.createElement('button');
      btn.type = 'button';
      btn.className = 'mp-filter-chip';
      btn.textContent = site.name;
      btn.dataset.siteId = String(site.id);
      const isActive = selected.includes(site.id);
      btn.setAttribute('aria-pressed', String(isActive));
      btn.addEventListener('click', () => {
        if (!mpPreSubState) return;
        const next = new Set(mpPreSubState.selectedSites);
        if (next.has(site.id)) {
          next.delete(site.id);
        } else {
          if (next.size >= MP_MAX_SEARCH_SITES) {
            showToast(`为避免远程主机负载过高，单次最多选择 ${MP_MAX_SEARCH_SITES} 个站点`);
            return;
          }
          next.add(site.id);
        }
        mpPreSubState.selectedSites = Array.from(next);
        renderMPPreSubSitesBar();
      });
      mpPreSubSitesList.append(btn);
    }
  }

  function renderMPPreSubSearchMessage(kind, text) {
    if (!mpPreSubSearchResults) return;
    mpPreSubSearchResults.replaceChildren();
    const box = document.createElement('div');
    box.className = 'mp-presub-state ' + kind;
    box.textContent = text;
    mpPreSubSearchResults.append(box);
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

    const resCounts = new Map();
    for (const h of hits) {
      const b = getResBucket(h);
      resCounts.set(b, (resCounts.get(b) || 0) + 1);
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
  }

  async function runMPPreSubSearch() {
    if (!mpPreSubState) return;
    const chosenSites = mpPreSubState.selectedSites || [];
    if (chosenSites.length === 0) {
      renderMPPreSubSearchMessage('is-error', `请先勾选 1～${MP_MAX_SEARCH_SITES} 个站点再检索。`);
      return;
    }
    const isMovie = mpPreSubState.work.kind === 'movie';
    const epNum = Number(mpPreSubEpisodeInput?.value || 1) || 1;
    mpPreSubSearchController?.abort();
    const controller = mpPreSubSearchController = new AbortController();
    if (mpPreSubSearchGo) {
      mpPreSubSearchGo.disabled = true;
      mpPreSubSearchGo.textContent = '检索中…';
    }
    renderMPPreSubSearchMessage(
      'is-loading',
      isMovie
        ? `正在从 ${chosenSites.length} 个站点检索参考资源…`
        : `正在从 ${chosenSites.length} 个站点检索第 ${epNum} 集参考资源…`,
    );
    try {
      const resp = await fetch('/api/mp/episode/search', {
        method: 'POST',
        headers: {'Content-Type': 'application/json', 'X-Juhou-Action': '1'},
        body: JSON.stringify({
          sub_id: 0,
          tmdbid: Number(mpPreSubState.work.tmdbId || 0),
          title: mpPreSubState.work.title || '',
          season: mpPreSubState.work.kind === 'movie' ? 0 : Number(mpPreSubState.work.season || 1),
          episode: mpPreSubState.work.kind === 'movie' ? 1 : epNum,
          sites: chosenSites,
        }),
        signal: controller.signal,
      });
      const data = await resp.json().catch(() => ({}));
      if (controller.signal.aborted) return;
      if (!resp.ok || data.ok === false) throw new Error(data.error || '检索失败');
      renderMPPreSubSearchResults(data.results);
    } catch (err) {
      if (err && err.name === 'AbortError') return;
      renderMPPreSubSearchMessage('is-error', err.message || '检索失败');
    } finally {
      if (!controller.signal.aborted && mpPreSubSearchGo) {
        mpPreSubSearchGo.disabled = false;
        mpPreSubSearchGo.textContent = '检索';
      }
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

  function openMPPreSubModal(work, card) {
    if (!mpPreSubDialog || !mpPreSubDialog.showModal) return;
    mpPreSubSearchController?.abort();
    const isMovie = work.kind === 'movie';
    mpPreSubState = {
      work,
      card,
      selectedSites: [],
    };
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
    if (mpPreSubEpisodeField) mpPreSubEpisodeField.hidden = isMovie;
    if (mpPreSubEpisodeInput) mpPreSubEpisodeInput.value = '1';
    renderMPPreSubSitesBar();
    renderMPPreSubForm();
    renderMPPreSubSearchMessage('is-empty', '勾选 1～5 个站点后点击「检索」，可预览种子并一键套用画质规格。');
    if (mpPreSubSubmit) {
      mpPreSubSubmit.disabled = false;
      mpPreSubSubmit.textContent = '订阅';
    }
    mpPreSubDialog.showModal();
    mpPreSubTitle?.focus({preventScroll: true});
    void loadMPSites().then(() => renderMPPreSubSitesBar());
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
      syncFollowToggle();
      applyFilter();
      mpPreSubDialog.close();
      dialog.close();
      showToast(data.message || `已加入 MoviePilot 订阅：${work.title}`);
      if (work.mpSubId > 0) {
        void openMPModalWithWork(work, card);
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
    mpPreSubSubmit?.addEventListener('click', () => {
      void submitMPPreSub();
    });
  }

  function renderMPRulesCard(work, detail) {
    if (!mpModalRulesCard) return;
    mpModalRulesCard.replaceChildren();
    const sub = detail?.subscription || {};
    const subId = sub.id || work.mpSubId || 0;

    const head = document.createElement('div');
    head.className = 'mp-rules-head';
    const title = document.createElement('span');
    title.className = 'mp-prog-title';
    title.textContent = '订阅规则';
    head.append(title);
    if (!mpRulesEditing && subId > 0) {
      const editBtn = document.createElement('button');
      editBtn.type = 'button';
      editBtn.className = 'mp-inline-edit-btn';
      editBtn.textContent = '编辑';
      editBtn.addEventListener('click', () => {
        mpRulesEditing = true;
        renderMPRulesCard(work, detail);
      });
      head.append(editBtn);
    }
    mpModalRulesCard.append(head);

    if (!mpRulesEditing) {
      const items = [];
      if (sub.resolution) items.push(['分辨率', findRuleOptionLabel(MP_RESOLUTION_OPTIONS, sub.resolution)]);
      if (sub.quality) items.push(['质量', findRuleOptionLabel(MP_QUALITY_OPTIONS, sub.quality)]);
      if (sub.effect) items.push(['视频特效', findRuleOptionLabel(MP_EFFECT_OPTIONS, sub.effect)]);
      if (sub.include) items.push(['包含词', sub.include]);
      if (sub.exclude) items.push(['排除词', sub.exclude]);
      if (sub.save_path) items.push(['保存路径', sub.save_path]);
      if (items.length === 0) items.push(['过滤规则', '跟随系统默认']);
      items.push(['洗版', (sub.best_version ?? work.mpBestVersion) ? '已开启' : '关闭']);
      if (work.kind !== 'movie') {
        const total = sub.total_episode || work.mpTotalEp || 0;
        const start = sub.start_episode > 1 ? ` · 第 ${sub.start_episode} 集起` : '';
        items.push(['集数范围', (total > 0 ? `共 ${total} 集` : '自动识别') + start]);
      }

      const grid = document.createElement('div');
      grid.className = 'mp-rule-chips-grid';
      for (const [k, v] of items) {
        const cell = document.createElement('div');
        cell.className = 'mp-rule-cell';
        const lbl = document.createElement('span');
        lbl.className = 'mp-rule-lbl';
        lbl.textContent = k;
        const val = document.createElement('span');
        val.className = 'mp-rule-val';
        val.textContent = v;
        val.title = v;
        cell.append(lbl, val);
        grid.append(cell);
      }
      mpModalRulesCard.append(grid);
      return;
    }

    const form = document.createElement('form');
    form.className = 'mp-rule-form';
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

    const makeSelectField = (label, id, currentValue, options) => {
      const wrap = document.createElement('label');
      wrap.className = 'mp-field';
      const s = document.createElement('span');
      s.textContent = label;
      const sel = document.createElement('select');
      sel.className = 'mp-select';
      sel.id = id;
      const val = (currentValue || '').trim();
      let matched = false;
      for (const opt of options) {
        const optionEl = document.createElement('option');
        optionEl.value = opt.value;
        optionEl.textContent = opt.label;
        if (opt.value === val) {
          optionEl.selected = true;
          matched = true;
        }
        sel.append(optionEl);
      }
      if (!matched && val !== '') {
        const customEl = document.createElement('option');
        customEl.value = val;
        customEl.textContent = `当前: ${findRuleOptionLabel(options, val)}`;
        customEl.selected = true;
        sel.insertBefore(customEl, sel.children[1] || null);
      }
      wrap.append(s, sel);
      return wrap;
    };

    const g1 = document.createElement('div');
    g1.className = 'mp-rule-form-grid';
    g1.append(
      makeSelectField('分辨率', 'mp-edit-res', sub.resolution || '', MP_RESOLUTION_OPTIONS),
      makeSelectField('质量', 'mp-edit-qual', sub.quality || '', MP_QUALITY_OPTIONS),
      makeSelectField('视频特效', 'mp-edit-eff', sub.effect || '', MP_EFFECT_OPTIONS),
      makeField('保存路径', 'mp-edit-path', sub.save_path || '', 'text', '系统默认'),
      makeField('包含词', 'mp-edit-inc', sub.include || '', 'text', '正则或 | 分隔'),
      makeField('排除词', 'mp-edit-exc', sub.exclude || '', 'text', '正则或 | 分隔'),
    );
    if (work.kind !== 'movie') {
      g1.append(
        makeField('总集数', 'mp-edit-total', String(sub.total_episode || work.mpTotalEp || ''), 'number', '0'),
        makeField('起始集数', 'mp-edit-start', String(sub.start_episode || 1), 'number', '1'),
      );
    }

    const bestLabel = document.createElement('label');
    bestLabel.className = 'mp-check-field';
    const bestCheck = document.createElement('input');
    bestCheck.type = 'checkbox';
    bestCheck.id = 'mp-edit-best';
    bestCheck.checked = Boolean(sub.best_version ?? work.mpBestVersion);
    const bestText = document.createElement('span');
    bestText.textContent = '开启洗版（自动升级更高规格资源）';
    bestLabel.append(bestCheck, bestText);

    const actions = document.createElement('div');
    actions.className = 'mp-rule-bar';
    const cancelBtn = document.createElement('button');
    cancelBtn.type = 'button';
    cancelBtn.className = 'btn btn--sm';
    cancelBtn.textContent = '取消';
    cancelBtn.addEventListener('click', () => {
      mpRulesEditing = false;
      renderMPRulesCard(work, detail);
    });
    const saveBtn = document.createElement('button');
    saveBtn.type = 'submit';
    saveBtn.className = 'btn btn--primary btn--sm';
    saveBtn.textContent = '保存';
    actions.append(cancelBtn, saveBtn);

    form.append(g1, bestLabel, actions);
    form.addEventListener('submit', async (e) => {
      e.preventDefault();
      saveBtn.disabled = true;
      saveBtn.textContent = '保存中…';
      try {
        const body = {
          id: subId,
          resolution: document.getElementById('mp-edit-res')?.value.trim() || '',
          quality: document.getElementById('mp-edit-qual')?.value.trim() || '',
          effect: document.getElementById('mp-edit-eff')?.value.trim() || '',
          save_path: document.getElementById('mp-edit-path')?.value.trim() || '',
          include: document.getElementById('mp-edit-inc')?.value.trim() || '',
          exclude: document.getElementById('mp-edit-exc')?.value.trim() || '',
          best_version: bestCheck.checked ? 1 : 0,
        };
        if (work.kind !== 'movie') {
          const tVal = Number(document.getElementById('mp-edit-total')?.value || 0);
          const sVal = Number(document.getElementById('mp-edit-start')?.value || 1);
          if (tVal > 0) body.total_episode = tVal;
          if (sVal > 0) body.start_episode = sVal;
        }
        const data = await callMPAPI('/api/mp/subscribe/update', body);
        mpRulesEditing = false;
        if (data.subscription) {
          if (!mpCurrentDetail) mpCurrentDetail = {};
          mpCurrentDetail.subscription = data.subscription;
          work.mpBestVersion = Boolean(data.subscription.best_version);
          work.mpTotalEp = data.subscription.total_episode || work.mpTotalEp;
          work.mpLackEp = data.subscription.lack_episode ?? work.mpLackEp;
          syncCardBadges(activeCard, {
            mpSubscribed: true,
            mpTotal: work.mpTotalEp,
            mpLack: work.mpLackEp,
            mpBest: work.mpBestVersion,
          });
        }
        renderMPHeader(work, mpCurrentDetail);
        renderMPProgressCard(work, mpCurrentDetail);
        renderMPRulesCard(work, mpCurrentDetail);
        showToast(data.message || '已保存订阅规则');
      } catch (err) {
        showToast(err.message || '保存规则失败');
        saveBtn.disabled = false;
        saveBtn.textContent = '保存';
      }
    });
    mpModalRulesCard.append(form);
  }

  async function callMPAPI(url, body) {
    const resp = await fetch(url, {
      method: 'POST',
      headers: {
        'Content-Type': 'application/json',
        'X-Juhou-Action': '1',
      },
      body: JSON.stringify(body || {}),
    });
    const data = await resp.json().catch(() => ({}));
    if (!resp.ok || data.ok === false) {
      throw new Error(data.error || 'MoviePilot 请求失败');
    }
    return data;
  }

  function syncMPModalLinks(work, detail) {
    const embyBtn = document.getElementById('mp-modal-emby-open');
    const panBtn = document.getElementById('mp-modal-pan');
    const itemId = detail?.emby_item_id || work.embyItemId || '';
    const inLib = Boolean(detail ? detail.emby_in_library : work.embyInLibrary);
    if (embyBtn) {
      const playURL = inLib ? buildEmbyPlayURL(itemId) : '';
      if (playURL) {
        embyBtn.href = playURL;
        embyBtn.hidden = false;
      } else {
        embyBtn.hidden = true;
      }
    }
    if (panBtn) {
      const isMovie = work.kind === 'movie' || detail?.subscription?.type === '电影';
      const tmdbId = Number(detail?.tmdb_id || detail?.subscription?.tmdbid || work.tmdbId || 0);
      const title = detail?.subscription?.name || work.title || '';
      const panURL = isMovie
        ? (tmdbId > 0 ? `https://re0.me/tmdb/movie/${tmdbId}` : (title ? `https://re0.me/search?tab=media&query=${encodeURIComponent(title)}&page=1&type=movie` : ''))
        : buildTVPanURL(tmdbId, title);
      if (panURL) {
        panBtn.href = panURL;
        panBtn.hidden = false;
      } else {
        panBtn.hidden = true;
      }
    }
  }

  function renderMPUpdateCalendar(work) {
    mpModalCalendarNote.hidden = renderModalSchedule(work, mpModalSchedule, {
      minDays: 1,
      trackProgress: false,
    });
  }

  function renderMPDramaExtras(work) {
    const isDrama = work.kind === 'drama';
    renderModalCast(isDrama ? work.cast || [] : [], work, mpModalCast);
    mpModalCalendarCard.hidden = !isDrama;
    if (!isDrama) return;
    renderMPUpdateCalendar(work);
    mpModalCalendarNote.textContent = '暂无可用的分集排期。';
  }

  async function loadMPDramaExtras(work, id, season, signal) {
    if (work.kind !== 'drama' || !(id > 0) || !(season > 0)) return;
    const needsCast = !mpModalCast.querySelector('.dialog-cast-link');
    const needsSchedule = mpModalSchedule.hidden;
    if (!needsCast && !needsSchedule) return;
    if (needsSchedule) mpModalCalendarNote.textContent = '正在读取更新排期…';
    try {
      const response = await fetch(`/api/tv/${id}/season/${season}/details`, {signal});
      if (!response.ok) return;
      const data = await response.json();
      if (signal.aborted || !mpDialog.open || activeWork !== work) return;
      if (needsCast && data.cast?.length) renderModalCast(data.cast, {...work, tmdbId: id}, mpModalCast);
      if (needsSchedule) {
        const seasonWork = {...work, schedule: data.schedule, seasonDetail: data.season_detail};
        renderMPUpdateCalendar(seasonWork);
      }
    } catch {
      // Keep local cast and dates when the season lookup fails.
    } finally {
      if (!signal.aborted && mpDialog.open && activeWork === work && mpModalSchedule.hidden) {
        mpModalCalendarNote.textContent = '暂无可用的分集排期。';
      }
    }
  }

  async function openMPModalWithWork(work, card) {
    if (!mpDialog || !mpDialog.showModal) {
      openModalWithWork(work, card);
      return;
    }
    activeCard = card || (work.key ? document.querySelector(`.card[data-key="${CSS.escape(work.key)}"]`) : null);
    activeWork = work;
    mpCurrentDetail = null;
    mpRulesEditing = false;
    mpProgressViewState = {subId: Number(work.mpSubId || 0), pageIdx: -1, missingOnly: false, highlightEp: 0, hasDetail: false};

    const isDrama = work.kind === 'drama';
    if (mpDialog.classList.contains('detail-dialog--drama') !== isDrama) {
      mpDialog.classList.toggle('detail-dialog--drama', isDrama);
      if (isDrama) {
        mpModalOverviewColumn.prepend(mpModalHeader);
        mpModalManagementMeta.append(mpModalState, mpModalMeta, mpModalUpdated);
      } else {
        mpModalBody.before(mpModalHeader);
        mpModalTitle.after(mpModalState);
        mpModalHeader.querySelector('.mp-modal-head-main').append(mpModalMeta, mpModalUpdated);
      }
      mpModalManagementMeta.hidden = !isDrama;
      mpModalDone.hidden = !isDrama;
    }

    renderMPHeader(work, null);
    renderMPProgressCard(work, null);
    renderMPRulesCard(work, null);
    syncMPModalLinks(work, null);

    mpDialog.showModal();
    if (mpModalBody) mpModalBody.scrollTop = 0;
    mpModalTitle?.focus({preventScroll: true});
    renderMPDramaExtras(work);

    mpDetailController?.abort();
    const controller = mpDetailController = new AbortController();
    const season = Number(work.season);
    const hasSeasonTarget = work.tmdbId > 0 && season > 0;
    if (hasSeasonTarget || !(work.mpSubId > 0)) {
      void loadMPDramaExtras(work, work.tmdbId, season || 1, controller.signal);
    }
    if (!(work.mpSubId > 0)) return;
    try {
      const resp = await fetch('/api/mp/subscribe/detail?id=' + encodeURIComponent(work.mpSubId), {
        signal: controller.signal,
        cache: 'no-store',
      });
      const detail = await resp.json().catch(() => ({}));
      if (controller.signal.aborted || !resp.ok || detail.ok === false) return;
      mpCurrentDetail = detail;
      renderMPHeader(work, detail);
      renderMPProgressCard(work, detail);
      renderMPRulesCard(work, detail);
      syncMPModalLinks(work, detail);
    } catch (err) {
      if (err && err.name === 'AbortError') return;
    } finally {
      if (!hasSeasonTarget && !controller.signal.aborted && mpDialog.open && activeWork === work) {
        const id = mpCurrentDetail?.tmdb_id || work.tmdbId;
        const subSeason = mpCurrentDetail?.subscription?.season || season || 1;
        void loadMPDramaExtras(work, id, subSeason, controller.signal);
      }
    }
  }

  function syncModalCastFade(list) {
    const hasMore = list.clientWidth > 0 && list.scrollWidth - list.clientWidth - list.scrollLeft > 1;
    list.classList.toggle('has-more', hasMore);
  }

  function renderModalCast(actors, work, list = modalCast) {
    const back = new URL(location.href);
    back.searchParams.delete('work');
    if (work.tmdbId > 0) {
      back.searchParams.set('work', `${work.kind === 'movie' ? 'movie' : 'tv'}:${work.tmdbId}`);
    }
    const from = encodeURIComponent(back.pathname + back.search);
    const cards = actors.map((actor) => {
      const item = document.createElement('li');
      const portrait = document.createElement('span');
      portrait.className = 'dialog-cast-avatar';
      portrait.setAttribute('aria-hidden', 'true');
      portrait.textContent = [...actor.name][0] || '';
      if (actor.avatar) {
        const image = document.createElement('img');
        image.alt = '';
        image.loading = 'lazy';
        image.decoding = 'async';
        image.addEventListener('error', () => image.remove(), {once: true});
        image.src = actor.avatar;
        portrait.append(image);
      }
      const name = document.createElement('strong');
      name.className = 'dialog-cast-name';
      name.textContent = name.title = actor.name;
      if (Number.isSafeInteger(actor.person_id) && actor.person_id > 0) {
        const link = document.createElement('a');
        link.className = 'dialog-cast-link';
        link.href = `/actors/${actor.person_id}?from=${from}`;
        link.setAttribute('aria-label', `查看演员：${actor.name}`);
        link.append(portrait, name);
        item.append(link);
      } else {
        item.append(portrait, name);
      }
      return item;
    });
    list.replaceChildren(...cards);
    list.hidden = cards.length === 0;
    list.scrollLeft = 0;
    syncModalCastFade(list);
  }

  async function loadModalMovieCast(work) {
    const id = work.tmdbId || Number(work.tmdb?.match(/\/movie\/(\d+)/)?.[1]);
    if (!Number.isSafeInteger(id) || id < 1 || work.cast?.some((actor) => actor.avatar)) return;
    try {
      const response = await fetch(`/api/movie/${id}/cast`);
      if (!response.ok) return;
      const cast = await response.json();
      if (dialog.open && activeWork === work && Array.isArray(cast) && cast.length) {
        renderModalCast(cast, work);
      }
    } catch {
      // Keep the locally available cast if TMDB is unavailable.
    }
  }

  function renderDetailPlatform(work, target) {
    target.replaceChildren();
    if (work.logos?.length) {
      for (const logo of work.logos) target.append(logo.cloneNode(true));
    } else if (work.platforms) {
      target.textContent = work.platforms;
    }
    target.hidden = !target.hasChildNodes();
  }

  function renderDramaHeaderText(work, meta, sub) {
    meta.textContent = [work.season ? `第 ${work.season} 季` : '', work.totalEp > 0 ? `共 ${work.totalEp} 集` : ''].filter(Boolean).join(' · ') || '剧集排期';
    const episodeNote = [work.episodes ? `第 ${work.episodes} 集` : '', work.releaseNote].filter(Boolean).join(' · ');
    sub.textContent = [work.rating ? `TMDB ${work.rating}` : '', episodeNote || work.state, work.genres].filter(Boolean).join(' · ');
    meta.hidden = false;
    sub.hidden = !sub.textContent;
  }

  function renderDetailOverview(overview, toggle, text) {
    overview.classList.remove('is-expanded');
    overview.textContent = text;
    overview.hidden = !text;
    toggle.textContent = '展开 ▾';
    toggle.hidden = true;
    if (text) {
      requestAnimationFrame(() => {
        toggle.hidden = overview.scrollHeight <= overview.clientHeight + 2;
      });
    }
  }

  function openModalWithWork(work, card) {
    if (!dialog || !dialog.showModal) return;
    activeCard = card || (work.key ? document.querySelector(`.card[data-key="${CSS.escape(work.key)}"]`) : null);
    activeWork = work;
    const isDrama = work.kind === 'drama';

    dialog.classList.add('detail-dialog--drama');
    modalDone.hidden = false;
    modalFooterActions.prepend(modalActions);

    modalPoster.replaceChildren();
    if (work.poster) {
      const img = document.createElement('img');
      img.src = work.poster;
      img.alt = '';
      modalPoster.append(img);
    }

    modalBadges.replaceChildren();

    renderDetailPlatform(work, modalPlatform);
    modalPlatform.classList.toggle('movie-platform-logos', !isDrama && work.logos?.length > 1);

    modalTitle.textContent = work.title;
    if (modalCopyFull) modalCopyFull.hidden = !work.title;
    let extraText = '';
    if (isDrama) {
      renderDramaHeaderText(work, modalMeta, modalSub);
      extraText = work.source ? `排期补充来源：${work.source}` : '';
      modalOpen.textContent = '分集排期';
    } else {
      modalMeta.textContent = work.info || (work.date ? `档期 · ${work.date}` : '电影排期');
      modalSub.textContent = [work.rating ? `TMDB ${work.rating}` : '', work.date ? `日期 ${work.date}` : '', work.year, work.genres].filter(Boolean).join(' · ');
      modalOpen.textContent = '详情';
    }

    modalSub.hidden = !modalSub.textContent;
    renderDetailOverview(modalHeadOverview, modalOverviewToggle, work.overview || '');
    modalOverview.textContent = '';
    modalOverview.hidden = true;

    renderModalCast(work.cast || [], work);

    const hasSchedule = isDrama ? renderModalSchedule(work) : false;
    if (!isDrama && modalSchedule) {
      modalSchedule.replaceChildren();
      modalSchedule.hidden = true;
    }
    if (extraText) {
      modalExtra.textContent = extraText;
      modalExtra.hidden = false;
    } else {
      modalExtra.textContent = '';
      modalExtra.hidden = true;
    }
    const hasMPBar = syncModalMPControls(work);
    if (modalContent) {
      modalContent.hidden = !hasMPBar && !hasSchedule && !extraText;
    }

    syncModalFollowButton(work.followed);

    if (work.page) {
      modalOpen.href = work.page;
      modalOpen.hidden = false;
    } else {
      modalOpen.hidden = true;
    }

    if (work.tmdb && work.tmdb !== work.page) {
      modalTmdb.href = work.tmdb;
      modalTmdb.hidden = false;
    } else {
      modalTmdb.hidden = true;
    }

    if (modalEmbyOpen) {
      const playURL = work.embyInLibrary ? buildEmbyPlayURL(work.embyItemId) : '';
      if (playURL) {
        modalEmbyOpen.href = playURL;
        modalEmbyOpen.hidden = false;
      } else {
        modalEmbyOpen.hidden = true;
      }
    }

    if (modalTvPan) {
      let panURL = '';
      if (isDrama) {
        panURL = buildTVPanURL(work.tmdbId, work.title);
      } else if (work.panSearchHref) {
        panURL = work.panSearchHref;
      } else if (Number(work.tmdbId) > 0) {
        panURL = `https://re0.me/tmdb/movie/${Number(work.tmdbId)}`;
      } else if (work.title) {
        panURL = `https://re0.me/search?keyword=${encodeURIComponent(work.title)}`;
      }
      if (panURL) {
        modalTvPan.href = panURL;
        modalTvPan.hidden = false;
      } else {
        modalTvPan.hidden = true;
      }
    }

    if (modalDouban) {
      if (work.title) {
        modalDouban.href = 'https://search.douban.com/movie/subject_search?search_text=' + encodeURIComponent(work.title);
        modalDouban.hidden = false;
      } else {
        modalDouban.hidden = true;
      }
    }

    dialog.showModal();
    modalScroll.scrollTop = 0;
    modalCast.scrollLeft = 0;
    syncModalCastFade(modalCast);
    modalTitle.focus({preventScroll: true});
    if (!isDrama) void loadModalMovieCast(work);
  }

  document.addEventListener('click', (e) => {
    const panLink = e.target.closest('a.film-reference[data-pan-title]');
    if (!panLink) return;
    const title = panLink.dataset.panTitle || '';
    if (title) {
      navigator.clipboard?.writeText(title).catch(() => {});
      showToast(`已复制「${title}」并打开搜盘`);
    }
  });

  for (const [overview, toggle] of [[modalHeadOverview, modalOverviewToggle], [mpModalOverview, mpModalOverviewToggle]]) {
    toggle?.addEventListener('click', () => {
      const expanded = overview.classList.toggle('is-expanded');
      toggle.textContent = expanded ? '收起 ▴' : '展开 ▾';
    });
  }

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
        void openMPModalWithWork(work, card);
      } else {
        openModalWithWork(work, card);
      }
    });
  }

  if (mpDialog) {
    mpModalClose?.addEventListener('click', () => mpDialog.close());
    mpModalDone?.addEventListener('click', () => mpDialog.close());
    mpDialog.addEventListener('click', (e) => {
      if (e.target === mpDialog) mpDialog.close();
    });
    mpDialog.addEventListener('close', () => {
      mpDetailController?.abort();
      mpModalToast.hidden = true;
      mpRulesEditing = false;
    });
    mpModalCopyBtn?.addEventListener('click', () => {
      if (activeWork?.title) void copyText(activeWork.title);
    });
    mpModalSearchBtn?.addEventListener('click', async () => {
      if (!activeWork || !(activeWork.mpSubId > 0)) return;
      const title = activeWork.title || '该订阅';
      const confirmed = await confirmAction({
        title: '确认触发立即补搜？',
        message: `将通知 MoviePilot 立即执行一次《${title}》的全站检索与下载匹配。`,
        confirmText: '开始补搜',
        danger: false,
      });
      if (!confirmed) return;
      const orig = mpModalSearchBtn.textContent;
      mpModalSearchBtn.disabled = true;
      mpModalSearchBtn.textContent = '搜索中…';
      try {
        const data = await callMPAPI('/api/mp/subscribe/search', {id: activeWork.mpSubId});
        showToast(data.message || '已触发 MoviePilot 立即搜索');
      } catch (err) {
        showToast(err.message || '触发搜索失败');
      } finally {
        mpModalSearchBtn.disabled = false;
        mpModalSearchBtn.textContent = orig;
      }
    });
    mpModalToggleStateBtn?.addEventListener('click', async () => {
      if (!activeWork || !(activeWork.mpSubId > 0)) return;
      const nextState = mpModalToggleStateBtn.dataset.targetState || 'S';
      const title = activeWork.title || '该订阅';
      const isPause = nextState === 'S';
      const confirmed = await confirmAction({
        title: isPause ? '确认暂停订阅？' : '确认恢复订阅？',
        message: isPause
          ? `将暂停 MoviePilot 对《${title}》的自动检索与追更，后续可随时恢复。`
          : `将恢复 MoviePilot 对《${title}》的自动检索与追更。`,
        confirmText: isPause ? '确认暂停' : '确认恢复',
        danger: isPause,
      });
      if (!confirmed) return;
      mpModalToggleStateBtn.disabled = true;
      try {
        const data = await callMPAPI('/api/mp/subscribe/status', {id: activeWork.mpSubId, state: nextState});
        if (!mpCurrentDetail) mpCurrentDetail = {subscription: {id: activeWork.mpSubId}};
        if (!mpCurrentDetail.subscription) mpCurrentDetail.subscription = {id: activeWork.mpSubId};
        mpCurrentDetail.subscription.state = data.state;
        mpCurrentDetail.state_label = data.state_label;
        activeWork.mpState = data.state_label;
        syncCardBadges(activeCard, {mpSubscribed: true, mpState: data.state_label});
        renderMPHeader(activeWork, mpCurrentDetail);
        showToast(data.message || `订阅状态已更新为「${data.state_label}」`);
      } catch (err) {
        mpModalToggleStateBtn.disabled = false;
        showToast(err.message || '更新状态失败');
      }
    });
    mpModalDeleteBtn?.addEventListener('click', async () => {
      if (!activeWork || !(activeWork.mpSubId > 0)) return;
      const title = activeWork.title || '该订阅';
      const confirmed = await confirmAction({
        title: '确认取消订阅？',
        message: `将从 MoviePilot 中移除《${title}》的订阅记录，不会删除已入库的本地文件。`,
        confirmText: '确认取消订阅',
        danger: true,
      });
      if (!confirmed) return;
      mpModalDeleteBtn.disabled = true;
      mpModalDeleteBtn.textContent = '取消中…';
      try {
        await callMPAPI('/api/mp/subscribe/delete', {id: activeWork.mpSubId});
        activeWork.mpSubscribed = false;
        activeWork.mpSubId = 0;
        activeWork.mpTotalEp = 0;
        activeWork.mpLackEp = 0;
        activeWork.mpDownloadedEp = 0;
        activeWork.mpAiredLack = 0;
        activeWork.followed = false;
        syncCardBadges(activeCard, {followed: false, mpSubscribed: false});
        syncFollowToggle();
        applyFilter();
        mpDialog.close();
        showToast(`已取消订阅：${title}`);
        if (new URLSearchParams(location.search).get('view') === 'following') {
          setTimeout(() => void navigateTo(location.href, false), 260);
        }
      } catch (err) {
        mpModalDeleteBtn.disabled = false;
        mpModalDeleteBtn.textContent = '取消订阅';
        showToast(err.message || '取消订阅失败');
      }
    });
  }

  if (mpEpSearchDialog) {
    mpEpSearchClose?.addEventListener('click', () => mpEpSearchDialog.close());
    mpEpSearchDialog.addEventListener('click', (e) => {
      if (e.target === mpEpSearchDialog) mpEpSearchDialog.close();
    });
    mpEpSearchDialog.addEventListener('close', () => {
      mpEpSearchController?.abort();
      mpEpHistoryController?.abort();
      if (mpEpSearchToast) mpEpSearchToast.hidden = true;
    });
    mpEpSearchGo?.addEventListener('click', () => {
      void runMPEpisodeSearch();
    });
    mpEpResSelect?.addEventListener('change', () => {
      mpEpSearchState.resFilter = mpEpResSelect.value || 'all';
      renderMPEpSearchResults();
    });
    mpEpQualSelect?.addEventListener('change', () => {
      mpEpSearchState.qualFilter = mpEpQualSelect.value || 'all';
      renderMPEpSearchResults();
    });
    mpEpSiteSelect?.addEventListener('change', () => {
      mpEpSearchState.siteFilter = mpEpSiteSelect.value || 'all';
      renderMPEpSearchResults();
    });
    mpEpExactToggle?.addEventListener('click', () => {
      mpEpSearchState.exactOnly = !mpEpSearchState.exactOnly;
      renderMPEpSearchResults();
    });
    mpEpFreeToggle?.addEventListener('click', () => {
      mpEpSearchState.freeOnly = !mpEpSearchState.freeOnly;
      renderMPEpSearchResults();
    });
    mpEpKeywordInput?.addEventListener('input', () => {
      mpEpSearchState.keyword = mpEpKeywordInput.value || '';
      renderMPEpSearchResults();
    });
    mpEpSortSelect?.addEventListener('change', () => {
      mpEpSearchState.sort = mpEpSortSelect.value || 'default';
      renderMPEpSearchResults();
    });
  }

  if (actorModal) {
    function closeActorModal() {
      if (!actorModal.open || actorModal.classList.contains('is-closing')) return;
      actorModal.classList.add('is-closing');
      const animation = actorModal.getAnimations?.().find((item) => item.animationName === 'actor-modal-exit');
      const finish = () => actorModal.close();
      if (animation) animation.finished.then(finish, finish);
      else finish();
    }

    function openCastMember(e) {
      const link = e.target.closest('.dialog-cast-link');
      if (!link || e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey ||
        !window.matchMedia('(min-width: 900px) and (hover: hover)').matches) return;
      e.preventDefault();
      actorModalLoading.hidden = false;
      actorModalFrame.src = link.href;
      actorModal.showModal();
    }
    for (const list of [modalCast, mpModalCast]) {
      list.addEventListener('click', openCastMember);
      list.addEventListener('scroll', () => syncModalCastFade(list), {passive: true});
    }
    window.addEventListener('resize', () => {
      syncModalCastFade(modalCast);
      syncModalCastFade(mpModalCast);
    });
    actorModalClose.addEventListener('click', closeActorModal);
    actorModal.addEventListener('click', (e) => {
      if (e.target === actorModal) closeActorModal();
    });
    actorModal.addEventListener('cancel', (e) => {
      e.preventDefault();
      closeActorModal();
    });
    actorModal.addEventListener('close', () => {
      actorModal.classList.remove('is-closing');
      actorModalFrame.classList.remove('is-ready');
      actorModalFrame.removeAttribute('src');
      actorModalLoading.hidden = true;
    });
    function revealActorContent() {
      const content = actorModalFrame.contentDocument;
      if (!actorModal.open || !content || content.URL === 'about:blank' ||
        actorModalFrame.classList.contains('is-ready')) return;
      actorModalFrame.classList.add('is-ready');
      content.addEventListener('keydown', (e) => {
        if (e.key !== 'Escape' || !actorModal.open) return;
        e.preventDefault();
        closeActorModal();
      });
    }

    actorModalFrame.addEventListener('actor-ready', revealActorContent);
    actorModalFrame.addEventListener('load', revealActorContent);
    actorModalFrame.addEventListener('actor-episode-search', (event) => {
      if (!actorModal.open) return;
      const {work, season, episode} = event.detail || {};
      if (openWorkEpisodeSearch(work, season, episode)) event.preventDefault();
    });
  }

  if (dialog) {
    modalClose?.addEventListener('click', () => dialog.close());
    modalDone?.addEventListener('click', () => dialog.close());
    dialog.addEventListener('close', () => { modalToast.hidden = true; });
    dialog.addEventListener('click', (e) => {
      if (e.target === dialog) dialog.close();
    });
    modalCopyFull?.addEventListener('click', () => {
      if (activeWork?.title) void copyText(activeWork.title);
    });

    modalFollow?.addEventListener('click', async () => {
      if (!activeWork) return;
      const key = activeWork.key;
      const title = activeWork.title || '';
      const next = !activeWork.followed;
      try {
        await savePref(key, next ? 'follow' : 'clear', title);
        activeWork.followed = next;
        syncModalFollowButton(next);
        syncCardBadges(activeCard, {followed: next, airedMax: activeWork.airedMax});
        syncFollowToggle();
        applyFilter();
        showToast(next ? `已加入追更：${title}` : `已取消追更：${title}`);
        if (new URLSearchParams(location.search).get('view') === 'following') {
          setTimeout(() => void navigateTo(location.href, false), 300);
        }
      } catch {
        showToast('保存追更状态失败');
      }
    });

    modalHide?.addEventListener('click', async () => {
      if (!activeWork) return;
      const key = activeWork.key;
      const title = activeWork.title || '';
      const confirmed = await confirmAction({
        title: '确认隐藏此作品？',
        message: `隐藏后《${title}》将不再显示在排期列表中，可随时在页底「已隐藏记录」中恢复。`,
        confirmText: '确认隐藏',
        danger: true,
      });
      if (!confirmed) return;
      try {
        const data = await savePref(key, 'hide', title);
        if (activeCard) {
          activeCard.dataset.removed = '1';
          activeCard.dataset.followed = '';
        }
        syncFollowToggle();
        applyFilter();
        renderHiddenDrawer(data.hidden || []);
        dialog.close();
        showToast(`已隐藏《${title}》，可在页底恢复`);
      } catch {
        showToast('隐藏操作失败');
      }
    });

    modalMpAction?.addEventListener('click', () => {
      if (!activeWork || !(activeWork.tmdbId > 0)) return;
      openMPPreSubModal(activeWork, activeCard);
    });
  }

  // MoviePilot v3 setup & sync controls on /?view=following
  async function postMPJSON(url, body) {
    const resp = await fetch(url, {
      method: 'POST',
      headers: {
        'Content-Type': 'application/json',
        'X-Juhou-Action': '1',
      },
      body: JSON.stringify(body || {}),
    });
    const data = await resp.json().catch(() => ({}));
    return {ok: resp.ok && data.ok !== false, data};
  }

  document.addEventListener('click', async (e) => {
    const toggleBtn = e.target.closest('[data-mp-toggle-setup]');
    if (toggleBtn) {
      const panel = document.getElementById('mp-setup-panel');
      if (!panel) return;
      panel.hidden = !panel.hidden;
      for (const b of document.querySelectorAll('[data-mp-toggle-setup]')) {
        b.setAttribute('aria-expanded', String(!panel.hidden));
      }
      if (!panel.hidden) {
        const embyPanel = document.getElementById('emby-setup-panel');
        if (embyPanel) embyPanel.hidden = true;
        document.getElementById('mp-url-input')?.focus();
      }
      return;
    }

    const embyToggleBtn = e.target.closest('[data-emby-toggle-setup]');
    if (embyToggleBtn) {
      const panel = document.getElementById('emby-setup-panel');
      if (!panel) return;
      panel.hidden = !panel.hidden;
      for (const b of document.querySelectorAll('[data-emby-toggle-setup]')) {
        b.setAttribute('aria-expanded', String(!panel.hidden));
      }
      if (!panel.hidden) {
        const mpPanel = document.getElementById('mp-setup-panel');
        if (mpPanel) mpPanel.hidden = true;
        document.getElementById('emby-url-input')?.focus();
      }
      return;
    }

    const embyRecentBtn = e.target.closest('[data-emby-recent-sync]');
    if (embyRecentBtn) {
      embyRecentBtn.disabled = true;
      const orig = embyRecentBtn.textContent;
      embyRecentBtn.textContent = '核对中…';
      try {
        const res = await postMPJSON('/api/emby/sync', {});
        if (!res.ok) throw new Error(res.data.error || 'Emby 核对失败');
        showToast(`已核对 Emby 最新入库 · 电影 ${res.data.movie_count ?? 0} 部`);
        await navigateTo(location.href, false);
      } catch (err) {
        embyRecentBtn.disabled = false;
        embyRecentBtn.textContent = orig;
        showToast(err.message || '核对失败');
      }
      return;
    }

    const syncBtn = e.target.closest('[data-mp-sync-btn]');
    if (syncBtn) {
      syncBtn.disabled = true;
      const orig = syncBtn.textContent;
      syncBtn.textContent = '同步中…';
      try {
        const mpRes = await postMPJSON('/api/mp/sync', {});
        if (!mpRes.ok) throw new Error(mpRes.data.error || 'MoviePilot 同步失败');
        const embyRes = isEmbyConfigured() ? await postMPJSON('/api/emby/sync', {}) : null;
        let msg = `同步完成 · ${mpRes.data.sub_count ?? 0} 条订阅`;
        if (embyRes) {
          if (embyRes.ok) {
            msg += ` · Emby ${embyRes.data.series_count ?? 0} 剧 / ${embyRes.data.movie_count ?? 0} 影`;
          } else {
            msg += `（Emby 同步出错: ${embyRes.data.error || '失败'}）`;
          }
        }
        showToast(msg);
        await navigateTo(location.href, false);
      } catch (err) {
        syncBtn.disabled = false;
        syncBtn.textContent = orig;
        showToast(err.message || '同步失败');
      }
      return;
    }

    const themeBtn = e.target.closest('[data-theme-toggle]');
    if (themeBtn) {
      const isDark = document.documentElement.dataset.theme === 'dark';
      const next = isDark ? 'light' : 'dark';
      document.documentElement.dataset.theme = next;
      try { localStorage.setItem('juhou_theme', next); } catch {}
      const metaTheme = document.querySelector('meta[name="theme-color"]');
      if (metaTheme) metaTheme.content = next === 'dark' ? '#161615' : '#FAF9F5';
      return;
    }

    if (e.target.closest('#auth-logout-btn')) {
      const btn = e.target.closest('#auth-logout-btn');
      btn.disabled = true;
      try {
        await fetch('/logout', {method: 'POST'});
        location.href = '/login';
      } catch {
        btn.disabled = false;
      }
      return;
    }

    if (e.target.closest('#auth-clear-btn')) {
      const btn = e.target.closest('#auth-clear-btn');
      const confirmed = await confirmAction({
        title: '确认关闭访问密码保护？',
        message: '关闭后任何能访问本服务端口的人都无需登录即可打开页面与修改配置。',
        confirmText: '确认关闭',
        danger: true,
      });
      if (!confirmed) return;
      btn.disabled = true;
      try {
        const {ok, data} = await postMPJSON('/api/settings/auth', {clear: true});
        if (!ok) throw new Error(data.error || '关闭失败');
        showToast('已关闭访问密码保护');
        await navigateTo(location.href, false);
      } catch (err) {
        btn.disabled = false;
        showToast(err.message || '操作失败');
      }
      return;
    }

    if (e.target.closest('#tmdb-test-btn')) {
      const btn = e.target.closest('#tmdb-test-btn');
      const feedback = document.getElementById('tmdb-setup-feedback');
      const tokenVal = document.getElementById('tmdb-token-input')?.value.trim() || '';
      btn.disabled = true;
      if (feedback) {
        feedback.hidden = false;
        feedback.className = 'mp-setup-feedback';
        feedback.textContent = '正在测试 TMDB 令牌…';
      }
      try {
        const {ok, data} = await postMPJSON('/api/settings/tmdb/test', {read_token: tokenVal});
        if (!ok) throw new Error(data.error || '验证失败');
        if (feedback) {
          feedback.className = 'mp-setup-feedback is-ok';
          feedback.textContent = '✓ TMDB Read Access Token 验证通过';
        }
      } catch (err) {
        if (feedback) {
          feedback.className = 'mp-setup-feedback is-error';
          feedback.textContent = `✕ ${err.message || '验证失败'}`;
        }
      } finally {
        btn.disabled = false;
      }
      return;
    }

    if (e.target.closest('#tmdb-clear-btn')) {
      const btn = e.target.closest('#tmdb-clear-btn');
      const confirmed = await confirmAction({
        title: '确认清除 TMDB 令牌？',
        message: '将从配置文件移除 TMDB Read Access Token。若环境变量未提供令牌，依赖 TMDB 的排期与海外剧更新将暂停。',
        confirmText: '确认清除',
        danger: true,
      });
      if (!confirmed) return;
      btn.disabled = true;
      try {
        const {ok, data} = await postMPJSON('/api/settings/tmdb', {clear: true});
        if (!ok) throw new Error(data.error || '清除失败');
        showToast('已清除配置文件中的 TMDB 令牌');
        await navigateTo(location.href, false);
      } catch (err) {
        btn.disabled = false;
        showToast(err.message || '操作失败');
      }
      return;
    }

    if (e.target.closest('#mp-test-btn')) {
      const btn = e.target.closest('#mp-test-btn');
      const feedback = document.getElementById('mp-setup-feedback');
      const urlVal = document.getElementById('mp-url-input')?.value.trim() || '';
      const keyVal = document.getElementById('mp-apikey-input')?.value.trim() || '';
      const userVal = document.getElementById('mp-user-input')?.value.trim() || '';
      const passVal = document.getElementById('mp-pass-input')?.value || '';
      btn.disabled = true;
      if (feedback) {
        feedback.hidden = false;
        feedback.className = 'mp-setup-feedback';
        feedback.textContent = '正在测试连接…';
      }
      try {
        const {ok, data} = await postMPJSON('/api/mp/test', {
          url: urlVal,
          api_key: keyVal,
          username: userVal,
          password: passVal,
        });
        if (!ok) throw new Error(data.error || '连接失败');
        if (feedback) {
          feedback.className = 'mp-setup-feedback is-ok';
          const ver = data.version ? `MoviePilot ${data.version}` : 'MoviePilot v3';
          feedback.textContent = `✓ 连接成功 · ${ver} · 读取到 ${data.sub_count ?? 0} 条订阅`;
        }
      } catch (err) {
        if (feedback) {
          feedback.className = 'mp-setup-feedback is-error';
          feedback.textContent = `✕ ${err.message || '连接失败'}`;
        }
      } finally {
        btn.disabled = false;
      }
      return;
    }

    if (e.target.closest('#mp-disconnect-btn')) {
      const btn = e.target.closest('#mp-disconnect-btn');
      const confirmed = await confirmAction({
        title: '确认断开 MoviePilot 连接？',
        message: '将清除本地保存的 MoviePilot 地址与密钥并停止自动同步，不会影响 MoviePilot 服务器上的数据。',
        confirmText: '确认断开',
        danger: true,
      });
      if (!confirmed) return;
      btn.disabled = true;
      try {
        const {ok, data} = await postMPJSON('/api/mp/config', {disconnect: true});
        if (!ok) throw new Error(data.error || '断开失败');
        showToast('已断开 MoviePilot 连接');
        await navigateTo(location.href, false);
      } catch (err) {
        btn.disabled = false;
        showToast(err.message || '操作失败');
      }
      return;
    }

    if (e.target.closest('#emby-test-btn')) {
      const btn = e.target.closest('#emby-test-btn');
      const feedback = document.getElementById('emby-setup-feedback');
      const urlVal = document.getElementById('emby-url-input')?.value.trim() || '';
      const keyVal = document.getElementById('emby-apikey-input')?.value.trim() || '';
      btn.disabled = true;
      if (feedback) {
        feedback.hidden = false;
        feedback.className = 'mp-setup-feedback';
        feedback.textContent = '正在测试 Emby 连接…';
      }
      try {
        const {ok, data} = await postMPJSON('/api/emby/test', {
          url: urlVal,
          api_key: keyVal,
        });
        if (!ok) throw new Error(data.error || '连接失败');
        if (feedback) {
          feedback.className = 'mp-setup-feedback is-ok';
          const name = data.server_name || 'Emby';
          const ver = data.version ? ` v${data.version}` : '';
          feedback.textContent = `✓ 连接成功 · ${name}${ver} · 剧集 ${data.series_count ?? 0} 部 / 电影 ${data.movie_count ?? 0} 部`;
        }
      } catch (err) {
        if (feedback) {
          feedback.className = 'mp-setup-feedback is-error';
          feedback.textContent = `✕ ${err.message || '连接失败'}`;
        }
      } finally {
        btn.disabled = false;
      }
      return;
    }

    if (e.target.closest('#emby-disconnect-btn')) {
      const btn = e.target.closest('#emby-disconnect-btn');
      const confirmed = await confirmAction({
        title: '确认断开 Emby 连接？',
        message: '将清除本地保存的 Emby 地址与 API Key 并停止媒体库进度核对，不会影响 Emby 服务器上的数据。',
        confirmText: '确认断开',
        danger: true,
      });
      if (!confirmed) return;
      btn.disabled = true;
      try {
        const {ok, data} = await postMPJSON('/api/emby/config', {disconnect: true});
        if (!ok) throw new Error(data.error || '断开失败');
        showToast('已断开 Emby 连接');
        await navigateTo(location.href, false);
      } catch (err) {
        btn.disabled = false;
        showToast(err.message || '操作失败');
      }
    }
  });

  document.addEventListener('submit', async (e) => {
    const authForm = e.target.closest('#auth-setup-form');
    if (authForm) {
      e.preventDefault();
      const saveBtn = document.getElementById('auth-save-btn');
      const idleLabel = saveBtn?.textContent;
      const feedback = document.getElementById('auth-setup-feedback');
      const pwdVal = document.getElementById('auth-password-input')?.value.trim() || '';
      if (saveBtn) {
        saveBtn.disabled = true;
        saveBtn.textContent = '保存中…';
      }
      try {
        const {ok, data} = await postMPJSON('/api/settings/auth', {password: pwdVal});
        if (!ok) throw new Error(data.error || '保存失败');
        showToast('访问密码已保存并即时生效');
        await navigateTo(location.href, false);
      } catch (err) {
        if (feedback) {
          feedback.hidden = false;
          feedback.className = 'mp-setup-feedback is-error';
          feedback.textContent = `✕ ${err.message || '保存失败'}`;
        }
      } finally {
        if (saveBtn) {
          saveBtn.disabled = false;
          saveBtn.textContent = idleLabel;
        }
      }
      return;
    }

    const tmdbForm = e.target.closest('#tmdb-setup-form');
    if (tmdbForm) {
      e.preventDefault();
      const saveBtn = document.getElementById('tmdb-save-btn');
      const feedback = document.getElementById('tmdb-setup-feedback');
      const tokenVal = document.getElementById('tmdb-token-input')?.value.trim() || '';
      if (saveBtn) {
        saveBtn.disabled = true;
        saveBtn.textContent = '保存中…';
      }
      try {
        const {ok, data} = await postMPJSON('/api/settings/tmdb', {read_token: tokenVal});
        if (!ok) throw new Error(data.error || '保存失败');
        showToast('已保存 TMDB 令牌，已即时生效并触发同步');
        await navigateTo(location.href, false);
      } catch (err) {
        if (feedback) {
          feedback.hidden = false;
          feedback.className = 'mp-setup-feedback is-error';
          feedback.textContent = `✕ ${err.message || '保存失败'}`;
        }
      } finally {
        if (saveBtn) {
          saveBtn.disabled = false;
          saveBtn.textContent = '保存';
        }
      }
      return;
    }

    const fanartForm = e.target.closest('#fanart-setup-form');
    if (fanartForm) {
      e.preventDefault();
      const clear = e.submitter?.value === 'clear';
      const feedback = fanartForm.querySelector('#fanart-setup-feedback');
      const buttons = fanartForm.querySelectorAll('button');
      buttons.forEach(button => { button.disabled = true; });
      feedback.hidden = false;
      feedback.className = 'mp-setup-feedback';
      feedback.textContent = clear ? '正在清除密钥…' : '正在验证 Fanart.tv 密钥…';
      try {
        const clientKey = fanartForm.querySelector('#fanart-key-input').value.trim();
        const {ok, data} = await postMPJSON('/api/settings/fanart', {client_key: clientKey, clear});
        if (!ok) throw new Error(data.error || '保存失败');
        showToast(clear ? '已清除 Fanart.tv 个人密钥' : 'Fanart.tv 海报已启用');
        await navigateTo(location.href, false);
      } catch (err) {
        feedback.className = 'mp-setup-feedback is-error';
        feedback.textContent = err.message || 'Fanart.tv 保存失败';
      } finally {
        buttons.forEach(button => { button.disabled = false; });
      }
      return;
    }

    const embyForm = e.target.closest('#emby-setup-form');
    if (embyForm) {
      e.preventDefault();
      const saveBtn = document.getElementById('emby-save-btn');
      const feedback = document.getElementById('emby-setup-feedback');
      const urlVal = document.getElementById('emby-url-input')?.value.trim() || '';
      const keyVal = document.getElementById('emby-apikey-input')?.value.trim() || '';
      if (saveBtn) {
        saveBtn.disabled = true;
        saveBtn.textContent = '保存中…';
      }
      try {
        const {ok, data} = await postMPJSON('/api/emby/config', {
          url: urlVal,
          api_key: keyVal,
        });
        if (!ok) throw new Error(data.error || '保存失败');
        if (data.status === 'error' && data.last_error) {
          if (feedback) {
            feedback.hidden = false;
            feedback.className = 'mp-setup-feedback is-error';
            feedback.textContent = `已保存设置，但同步出错：${data.last_error}`;
          }
          showToast('Emby 设置已保存，同步遇到错误');
        } else {
          showToast(`已连接 Emby · 剧集 ${data.series_count ?? 0} 部`);
          await navigateTo(location.href, false);
        }
      } catch (err) {
        if (feedback) {
          feedback.hidden = false;
          feedback.className = 'mp-setup-feedback is-error';
          feedback.textContent = `✕ ${err.message || '保存失败'}`;
        }
      } finally {
        if (saveBtn) {
          saveBtn.disabled = false;
          saveBtn.textContent = '保存';
        }
      }
      return;
    }

    const form = e.target.closest('#mp-setup-form');
    if (!form) return;
    e.preventDefault();
    const saveBtn = document.getElementById('mp-save-btn');
    const feedback = document.getElementById('mp-setup-feedback');
    const urlVal = document.getElementById('mp-url-input')?.value.trim() || '';
    const keyVal = document.getElementById('mp-apikey-input')?.value.trim() || '';
    const userVal = document.getElementById('mp-user-input')?.value.trim() || '';
    const passVal = document.getElementById('mp-pass-input')?.value || '';
    if (saveBtn) {
      saveBtn.disabled = true;
      saveBtn.textContent = '保存中…';
    }
    try {
      const {ok, data} = await postMPJSON('/api/mp/config', {
        url: urlVal,
        api_key: keyVal,
        username: userVal,
        password: passVal,
      });
      if (!ok) throw new Error(data.error || '保存失败');
      if (data.status === 'error' && data.last_error) {
        if (feedback) {
          feedback.hidden = false;
          feedback.className = 'mp-setup-feedback is-error';
          feedback.textContent = `已保存设置，但同步出错：${data.last_error}`;
        }
        showToast('设置已保存，同步遇到错误');
      } else {
        showToast(`已连接 MoviePilot · ${data.sub_count ?? 0} 条订阅`);
        await navigateTo(location.href, false);
      }
    } catch (err) {
      if (feedback) {
        feedback.hidden = false;
        feedback.className = 'mp-setup-feedback is-error';
        feedback.textContent = `✕ ${err.message || '保存失败'}`;
      }
    } finally {
      if (saveBtn) {
        saveBtn.disabled = false;
        saveBtn.textContent = '保存';
      }
    }
  });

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
      if (cmdScope === 'drama') return item.kind !== 'movie';
      if (cmdScope === 'emby') return Boolean(item.emby_in_library || item.source === 'emby');
      return true;
    });

    const groups = [];
    if (q) {
      const embyGroup = filtered.filter((it) => it.emby_in_library || it.source === 'emby');
      const schedGroup = filtered.filter((it) => !it.emby_in_library && it.source !== 'emby' && it.source !== 'tmdb');
      const tmdbGroup = filtered.filter((it) => !it.emby_in_library && it.source === 'tmdb');
      if (embyGroup.length) groups.push({label: `Emby 已入库 (${embyGroup.length})`, items: embyGroup});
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

        const actions = document.createElement('div');
        actions.className = 'cmd-row-actions';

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
          actions.append(embyLink);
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
          actions.append(panLink);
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
            openMPPreSubModal(work, matchedCard);
          });
          actions.append(subBtn);
        }

        li.append(posterWrap, info, actions);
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
    const {work, matchedCard} = buildCmdWork(sr);
    if (work.mpSubscribed) {
      void openMPModalWithWork(work, matchedCard);
    } else {
      openModalWithWork(work, matchedCard);
    }
  }

  async function openLinkedWork() {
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
      if (location.href !== current || dialog.open || mpDialog.open || cmdDialog.open) return;
      const matches = data.results?.filter((item) => item.tmdb_id === Number(id) &&
        item.kind === (medium === 'movie' ? 'movie' : 'drama')) || [];
      const result = (linkedEpisode && matches.find((item) => item.season === season)) || matches[0];
      if (result) {
        if (linkedEpisode && openWorkEpisodeSearch(buildCmdWork(result).work, season, episode)) return;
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

  function openCmdPalette() {
    if (!cmdDialog || !cmdDialog.showModal) return;
    if (confirmDialog?.open) confirmDialog.close();
    if (dialog?.open) dialog.close();
    if (mpDialog?.open) mpDialog.close();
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

  // Keyboard shortcuts: Cmd/Ctrl+K opens global search, "/" focuses local filter, Left/Right steps days, "T" jumps to today
  document.addEventListener('keydown', (e) => {
    if (actorModal?.open) return;
    if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === 'k') {
      e.preventDefault();
      if (cmdDialog?.open) cmdDialog.close();
      else openCmdPalette();
      return;
    }
    if (e.metaKey || e.ctrlKey || e.altKey) return;
    if (confirmDialog?.open || dialog?.open || mpDialog?.open || cmdDialog?.open) return;
    const tag = document.activeElement?.tagName;
    const typing = tag === 'INPUT' || tag === 'TEXTAREA' || tag === 'SELECT' || document.activeElement?.isContentEditable;
    const searchInput = document.querySelector('[data-grid-search]');
    if (e.key === '/' && !typing && searchInput) {
      e.preventDefault();
      searchInput.focus();
      searchInput.select();
      return;
    }
    if (e.key === 'Escape' && typing && searchInput && document.activeElement === searchInput) {
      searchInput.value = '';
      searchInput.dispatchEvent(new Event('input'));
      searchInput.blur();
      return;
    }
    if (!typing && (e.key === 't' || e.key === 'T')) {
      const todayLink = document.querySelector('.today-link');
      if (todayLink) {
        e.preventDefault();
        void navigateTo(todayLink.href, true);
      }
      return;
    }
    if (!typing && (e.key === 'ArrowLeft' || e.key === 'ArrowRight')) {
      const strip = Array.from(document.querySelectorAll('.calendar-strip a'));
      const idx = strip.findIndex((a) => a.getAttribute('aria-current') === 'date');
      if (idx >= 0) {
        const next = strip[idx + (e.key === 'ArrowRight' ? 1 : -1)];
        if (next) {
          void navigateTo(next.href, true);
        } else {
          const edge = document.querySelector(e.key === 'ArrowRight' ? '[data-next-week]' : '[data-prev-week]');
          if (edge) void navigateTo(edge.href, true);
        }
      }
    }
  });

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
    if (confirmDialog?.open || dialog?.open || mpDialog?.open || cmdDialog?.open || e.touches.length !== 1) {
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

  initPage();
  void openLinkedWork();
})();
