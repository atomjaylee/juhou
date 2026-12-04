(() => {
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
  const pager = toolbar.querySelector('.actor-work-pages');
  const previous = pager.querySelector('[data-actor-prev]');
  const next = pager.querySelector('[data-actor-next]');
  const indicator = pager.querySelector('[data-actor-page]');
  const wide = window.matchMedia('(min-width: 560px)');
  let kind = '';
  let page = 0;
  let previewRequest = null;
  let selectedLink = null;
  let listScrollY = 0;

  function render() {
    const size = wide.matches ? 12 : 8;
    const matching = kind ? cards.filter((card) => card.dataset.workKind === kind) : cards;
    const pageCount = Math.max(1, Math.ceil(matching.length / size));
    page = Math.min(Math.max(page, 0), pageCount - 1);
    const visible = matching.slice(page * size, (page + 1) * size);

    for (const card of cards) card.hidden = !visible.includes(card);
    for (const filter of filters) {
      filter.setAttribute('aria-pressed', String(filter.dataset.actorKind === kind));
    }
    pager.hidden = pageCount < 2;
    previous.disabled = page === 0;
    next.disabled = page === pageCount - 1;
    indicator.textContent = `${page + 1} / ${pageCount}`;
  }

  function showPage() {
    render();
    const margin = parseFloat(getComputedStyle(works).scrollMarginTop);
    if (works.getBoundingClientRect().top < margin) works.scrollIntoView({block: 'start'});
  }

  function closePreview() {
    previewRequest?.abort();
    preview.hidden = true;
    grid.hidden = false;
    toolbar.hidden = false;
    selectedLink?.focus({preventScroll: true});
    window.scrollTo(0, listScrollY);
  }

  async function showPreview(link, key, media, id) {
    previewRequest?.abort();
    const controller = previewRequest = new AbortController();
    selectedLink = link;
    listScrollY = window.scrollY;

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

    toolbar.hidden = true;
    grid.hidden = true;
    preview.hidden = false;
    works.scrollIntoView({block: 'start'});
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
      page = 0;
      showPage();
    });
  }
  previous.addEventListener('click', () => { page--; showPage(); });
  next.addEventListener('click', () => { page++; showPage(); });
  wide.addEventListener('change', render);
  render();
  toolbar.hidden = false;
})();
