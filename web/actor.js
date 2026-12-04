(() => {
  const works = document.querySelector('.actor-works');
  const toolbar = works?.querySelector('.actor-work-toolbar');
  if (!toolbar) return;

  const cards = Array.from(works.querySelectorAll('[data-work-kind]'));
  const filters = Array.from(toolbar.querySelectorAll('[data-actor-kind]'));
  const pager = toolbar.querySelector('.actor-work-pages');
  const previous = pager.querySelector('[data-actor-prev]');
  const next = pager.querySelector('[data-actor-next]');
  const indicator = pager.querySelector('[data-actor-page]');
  const wide = window.matchMedia('(min-width: 560px)');
  let kind = '';
  let page = 0;

  function render() {
    const size = wide.matches ? 8 : 6;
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
