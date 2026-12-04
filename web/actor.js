(() => {
  window.frameElement?.dispatchEvent(new Event('actor-ready'));

  if ('IntersectionObserver' in window) {
    const originals = new Map();
    const observer = new IntersectionObserver((entries) => {
      for (const entry of entries) {
        if (!entry.isIntersecting) continue;
        const image = entry.target;
        observer.unobserve(image);
        image.loading = 'eager';
        const original = image.dataset.original;
        let ready = originals.get(original);
        if (!ready) {
          const hd = new Image();
          hd.src = original;
          ready = hd.decode().then(() => true, () => false);
          originals.set(original, ready);
        }
        void ready.then((loaded) => {
          if (loaded) image.src = original;
        });
      }
    }, {rootMargin: '120px'});
    document.querySelectorAll('.actor-wall img[data-original]').forEach((image) => observer.observe(image));
  }

  const works = document.querySelector('.actor-works');
  const toolbar = works?.querySelector('.actor-work-toolbar');
  if (!toolbar) return;

  const cards = Array.from(works.querySelectorAll('[data-work-kind]'));
  const content = works.querySelector('.actor-work-content');
  const grid = works.querySelector('.actor-work-grid');
  const preview = works.querySelector('.actor-work-preview');
  const back = preview.querySelector('[data-preview-back]');
  const title = preview.querySelector('h2');
  const poster = preview.querySelector('.actor-preview-poster');
  const meta = preview.querySelector('.actor-preview-meta');
  const role = preview.querySelector('.actor-preview-role');
  const summary = preview.querySelector('.actor-preview-summary');
  const open = preview.querySelector('.actor-preview-open');
  const filters = Array.from(toolbar.querySelectorAll('[data-actor-kind]'));
  const libraryFilters = Array.from(toolbar.querySelectorAll('[data-actor-library]'));
  const empty = works.querySelector('[data-actor-filter-empty]');
  const episodeCheck = preview.querySelector('.actor-episode-check');
  const checkButton = episodeCheck.querySelector('[data-actor-check]');
  const seasonSelect = episodeCheck.querySelector('select');
  const checkResult = episodeCheck.querySelector('.actor-episode-result');
  const missingEpisodes = episodeCheck.querySelector('.actor-episode-missing');
  const embedded = document.documentElement.hasAttribute('data-actor-embedded');
  const scrollPort = embedded ? content : document.scrollingElement;
  if (embedded) content.tabIndex = 0;
  let kind = '';
  let library = '';
  let seriesId = 0;
  let previewRequest = null;
  let selectedLink = null;
  let listScrollY = 0;

  function render() {
    let hasMatches = false;
    for (const card of cards) {
      card.hidden = (Boolean(kind) && card.dataset.workKind !== kind) ||
        (Boolean(library) && card.dataset.workLibrary !== library);
      hasMatches ||= !card.hidden;
    }
    empty.hidden = hasMatches;
    for (const filter of filters) {
      filter.setAttribute('aria-pressed', String(filter.dataset.actorKind === kind));
    }
    for (const filter of libraryFilters) {
      filter.setAttribute('aria-pressed', String(filter.dataset.actorLibrary === library));
    }
  }

  function applyFilter() {
    render();
    if (embedded) {
      scrollPort.scrollTop = 0;
      return;
    }
    const margin = parseFloat(getComputedStyle(works).scrollMarginTop);
    if (works.getBoundingClientRect().top < margin) works.scrollIntoView({block: 'start'});
  }

  function closePreview() {
    previewRequest?.abort();
    preview.hidden = true;
    grid.hidden = false;
    toolbar.hidden = false;
    selectedLink?.focus({preventScroll: true});
    scrollPort.scrollTop = listScrollY;
  }

  async function showPreview(link, key, media, id) {
    previewRequest?.abort();
    const controller = previewRequest = new AbortController();
    selectedLink = link;
    listScrollY = scrollPort.scrollTop;

    title.textContent = link.querySelector('h3').textContent;
    const rating = link.querySelector('.actor-rating');
    const fields = [link.closest('[data-work-kind]').dataset.workKind, link.dataset.release];
    if (rating) fields.push(rating.textContent.trim());
    meta.textContent = fields.join(' · ');
    role.textContent = link.dataset.role ? '饰演 ' + link.dataset.role : '';
    role.hidden = !link.dataset.role;
    const thumbnail = link.querySelector('.actor-work-poster');
    if (thumbnail) poster.src = thumbnail.src;
    else poster.removeAttribute('src');
    poster.hidden = !thumbnail;
    summary.hidden = false;
    summary.textContent = '正在加载简介…';
    open.href = link.href;
    open.textContent = '打开完整详情';
    seriesId = media === 'drama' ? id : 0;
    episodeCheck.hidden = !seriesId;
    checkButton.disabled = false;
    checkButton.textContent = '缺集检测';
    seasonSelect.replaceChildren();
    seasonSelect.hidden = true;
    seasonSelect.disabled = false;
    checkResult.hidden = true;
    missingEpisodes.hidden = true;

    toolbar.hidden = true;
    grid.hidden = true;
    preview.hidden = false;
    if (embedded) scrollPort.scrollTop = 0;
    else works.scrollIntoView({block: 'start'});
    title.focus({preventScroll: true});

    try {
      const query = new URLSearchParams({q: 'tmdb:' + key, tmdb: '1'});
      const response = await fetch('/search?' + query, {signal: controller.signal});
      if (!response.ok) throw new Error('Work details unavailable');
      const data = await response.json();
      if (controller.signal.aborted) return;
      const work = data.results?.find((item) => item.tmdb_id === id && item.kind === media);
      summary.textContent = work?.overview || '';
      summary.hidden = !work?.overview;
      if (work?.poster) {
        poster.src = work.poster;
        poster.hidden = false;
      }
      if (work?.mp_subscribed) open.textContent = '查看订阅';
    } catch {
      if (!controller.signal.aborted) summary.hidden = true;
    }
  }

  async function detectMissingEpisodes() {
    if (!seriesId || checkButton.disabled) return;
    const {signal} = previewRequest;
    const season = seasonSelect.value;
    const path = '/api/tv/' + seriesId + '/missing-episodes' + (season ? '?season=' + encodeURIComponent(season) : '');
    checkButton.disabled = true;
    seasonSelect.disabled = true;
    checkResult.textContent = '正在核对分集排期和 Emby 片库…';
    checkResult.hidden = false;
    missingEpisodes.hidden = true;
    try {
      const response = await fetch(path, {signal});
      const result = await response.json();
      if (signal.aborted) return;
      checkResult.textContent = result.summary || '暂时无法检测缺集，请重试。';
      if (result.seasons?.length > 1) {
        const options = result.seasons.map(number => new Option('第 ' + number + ' 季', String(number)));
        seasonSelect.replaceChildren(...options);
        seasonSelect.value = String(result.season);
        seasonSelect.hidden = false;
      }
      if (result.missing) {
        missingEpisodes.textContent = '缺第 ' + result.missing + ' 集';
        missingEpisodes.hidden = false;
      }
    } catch {
      if (!signal.aborted) checkResult.textContent = '暂时无法检测缺集，请重试。';
    } finally {
      if (!signal.aborted) {
        checkButton.textContent = '重新检测';
        checkButton.disabled = false;
        seasonSelect.disabled = false;
      }
    }
  }

  grid.addEventListener('click', (event) => {
    const link = event.target.closest('.actor-work');
    if (!link || event.button !== 0 || event.ctrlKey || event.metaKey || event.shiftKey || event.altKey) return;
    const key = new URL(link.href).searchParams.get('work') || '';
    const work = /^(movie|tv):([1-9]\d*)$/.exec(key);
    if (!work) return;
    event.preventDefault();
    void showPreview(link, key, work[1] === 'movie' ? 'movie' : 'drama', Number(work[2]));
  });
  back.addEventListener('click', closePreview);
  checkButton.addEventListener('click', detectMissingEpisodes);
  seasonSelect.addEventListener('change', detectMissingEpisodes);
  preview.addEventListener('keydown', (event) => {
    if (event.key !== 'Escape') return;
    event.preventDefault();
    event.stopPropagation();
    closePreview();
  });

  for (const filter of filters) {
    const value = filter.dataset.actorKind;
    filter.hidden = Boolean(value) && !cards.some((card) => card.dataset.workKind === value);
    filter.addEventListener('click', () => {
      kind = value;
      applyFilter();
    });
  }
  for (const filter of libraryFilters) {
    filter.addEventListener('click', () => {
      library = filter.dataset.actorLibrary;
      applyFilter();
    });
  }
  render();
  toolbar.hidden = false;
})();
