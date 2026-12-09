const assert = require('node:assert/strict');
const {readFileSync} = require('node:fs');
const {join} = require('node:path');
const {test} = require('node:test');
const {runInNewContext} = require('node:vm');

const script = readFileSync(join(__dirname, '../web/js/re0-emby.user.js'), 'utf8');

function createMockElement(tagName = 'DIV') {
  const classes = new Set();
  const listeners = new Map();
  const attrs = new Map();
  const el = {
    tagName: tagName.toUpperCase(),
    nodeType: 1,
    id: '',
    style: {},
    dataset: {},
    children: [],
    parentElement: null,
    isConnected: false,
    _text: '',
    _html: '',
    get className() {
      return Array.from(classes).join(' ');
    },
    set className(value) {
      classes.clear();
      String(value || '').split(/\s+/).filter(Boolean).forEach(c => classes.add(c));
    },
    classList: {
      add(...names) { names.forEach(n => classes.add(n)); },
      remove(...names) { names.forEach(n => classes.delete(n)); },
      contains(name) { return classes.has(name); },
      toggle(name, force) {
        if (force === undefined) {
          if (classes.has(name)) { classes.delete(name); return false; }
          classes.add(name); return true;
        }
        if (force) classes.add(name);
        else classes.delete(name);
        return Boolean(force);
      },
    },
    get textContent() {
      if (el.children.length > 0) {
        return el.children.map(c => c.textContent).join('');
      }
      return el._text;
    },
    set textContent(value) {
      el._text = String(value ?? '');
      el.children = [];
    },
    get innerHTML() { return el._html; },
    set innerHTML(value) { el._html = String(value ?? ''); },
    setAttribute(name, value) { attrs.set(name, String(value)); },
    getAttribute(name) { return attrs.get(name) ?? null; },
    addEventListener(type, fn) {
      if (!listeners.has(type)) listeners.set(type, []);
      listeners.get(type).push(fn);
    },
    dispatchEvent(type, event = {}) {
      for (const fn of listeners.get(type) || []) fn(event);
    },
    append(...nodes) {
      for (const node of nodes) {
        node.parentElement = el;
        node.isConnected = el.isConnected || el.tagName === 'BODY' || el.tagName === 'HEAD';
        markConnected(node, node.isConnected);
        el.children.push(node);
      }
    },
    remove() {
      if (el.parentElement) {
        const idx = el.parentElement.children.indexOf(el);
        if (idx >= 0) el.parentElement.children.splice(idx, 1);
      }
      el.parentElement = null;
      markConnected(el, false);
    },
    find(predicate) {
      if (predicate(el)) return el;
      for (const child of el.children) {
        const hit = child.find?.(predicate);
        if (hit) return hit;
      }
      return null;
    },
  };
  return el;
}

function markConnected(node, value) {
  node.isConnected = value;
  for (const child of node.children || []) markConnected(child, value);
}

async function loadPage({config, onlyMissing = false, respond, page = 'detail', cardsData = null}) {
  const requests = [];
  const savedValues = new Map();
  if (config !== undefined) savedValues.set('emby', config);
  savedValues.set('onlyMissing', onlyMissing);

  const head = createMockElement('HEAD');
  head.isConnected = true;
  const body = createMockElement('BODY');
  body.isConnected = true;

  let placement = null;
  let detailBadge = null;

  const heading = createMockElement('H1');
  heading.textContent = '整容日记';
  heading.after = element => {
    placement = 'title';
    detailBadge = element;
    body.append(element);
  };

  const detailPoster = createMockElement('DIV');
  detailPoster.isConnected = true;
  const origDetailAppend = detailPoster.append.bind(detailPoster);
  detailPoster.append = (...els) => {
    placement = 'poster';
    detailBadge = els[0];
    origDetailAppend(...els);
  };

  const hero = {
    querySelector(selector) {
      if (selector.includes('Poster_poster__')) return detailPoster;
      return selector === 'h1' ? heading : null;
    },
  };

  const grid = createMockElement('UL');
  grid.isConnected = true;
  const builtCards = [];
  const specs = cardsData || (page === 'list' ? [{id: '286995', title: '整容日记', type: 'movie'}] : []);
  for (const spec of specs) {
    const li = createMockElement('LI');
    const card = createMockElement('A');
    card.href = `https://re0.me/tmdb/${spec.type || 'movie'}/${spec.id}`;
    const cardHeading = createMockElement('H3');
    cardHeading.textContent = spec.title;
    const cardPoster = createMockElement('DIV');
    cardPoster.isConnected = true;
    const origCardPosterAppend = cardPoster.append.bind(cardPoster);
    cardPoster.append = (...els) => {
      placement = 'poster';
      if (!detailBadge) detailBadge = els[0];
      origCardPosterAppend(...els);
    };
    card.querySelector = selector => {
      if (selector.includes('MediaCard_poster__')) return cardPoster;
      if (selector.startsWith('h3')) return cardHeading;
      return null;
    };
    li.querySelectorAll = () => [card];
    li.append(card);
    grid.append(li);
    builtCards.push({li, card, poster: cardPoster, heading: cardHeading});
  }
  body.append(grid);

  runInNewContext(script, {
    URL, URLSearchParams, setTimeout, clearTimeout,
    requestAnimationFrame: fn => queueMicrotask(fn),
    getComputedStyle: () => ({position: 'static'}),
    GM_getValue(key, fallback) {
      return savedValues.has(key) ? savedValues.get(key) : fallback;
    },
    GM_setValue(key, value) {
      savedValues.set(key, value);
    },
    GM_registerMenuCommand() {},
    GM_xmlhttpRequest(options) {
      requests.push(options);
      queueMicrotask(() => respond(options, requests.length));
      return {abort() {}};
    },
    IntersectionObserver: class {
      constructor(callback) { this.callback = callback; }
      observe(target) { queueMicrotask(() => this.callback([{target, isIntersecting: true}])); }
      unobserve() {}
    },
    MutationObserver: class { observe() {} },
    document: {
      head,
      body,
      documentElement: body,
      createElement: tag => createMockElement(tag),
      getElementById: id => head.find(e => e.id === id) || body.find(e => e.id === id),
      querySelectorAll: () => builtCards.map(c => c.card),
      querySelector(selector) {
        if (page === 'poster-detail' && selector.includes('MediaInfo_hero__')) return hero;
        return page !== 'list' && selector === 'main h1' ? heading : null;
      },
    },
    location: new URL(page === 'list' ? 'https://re0.me/movie' : 'https://re0.me/tmdb/movie/286995'),
    window: {addEventListener() {}},
  });

  await new Promise(setImmediate);
  await new Promise(setImmediate);

  const bar = body.find(e => e.id === 'juhou-re0-emby-bar');
  return {
    requests,
    badge: detailBadge,
    placement,
    poster: page === 'list' ? builtCards[0]?.poster : detailPoster,
    cards: builtCards,
    bar,
    savedValues,
    head,
  };
}

test('queries the configured Emby API directly using the work ID', async () => {
  const {requests, badge} = await loadPage({
    config: {url: 'https://media.example.test/server/web/index.html#!/home', key: 'test-key'},
    respond: req => req.onload({status: 200, response: {Items: [{Type: 'Movie', ProviderIds: {Tmdb: '286995'}}]}}),
  });
  assert.equal(requests.length, 1);
  const [req] = requests;
  const url = new URL(req.url);
  assert.equal(url.origin, 'https://media.example.test');
  assert.equal(url.pathname, '/server/emby/Items');
  assert.equal(url.searchParams.get('AnyProviderIdEquals'), 'tmdb.286995');
  assert.equal(url.searchParams.get('IncludeItemTypes'), 'Movie');
  assert.equal(url.searchParams.has('api_key'), false);
  assert.equal(req.headers['X-Emby-Token'], 'test-key');
  assert.equal(req.anonymous, true);
  assert.equal(req.redirect, 'error');
  assert.equal(badge.textContent, '已入库');
  assert.equal(badge.dataset.state, 'found');
  assert.ok(badge.classList.contains('is-found'));
});

test('tries the root API on 404 and distinguishes access failure from a missing work', async () => {
  const config = {url: 'http://localhost:8096', key: 'test-key'};
  const result = await loadPage({
    config,
    respond: (req, count) => req.onload(count === 1 ? {status: 404} : {status: 200, response: {Items: []}}),
  });
  assert.deepEqual(result.requests.map(req => new URL(req.url).pathname), ['/emby/Items', '/Items']);
  assert.equal(result.badge.textContent, '未入库');
  assert.ok(result.badge.classList.contains('is-missing'));

  const denied = await loadPage({config, respond: req => req.onload({status: 401})});
  assert.equal(denied.badge.textContent, '鉴权失败');
  assert.ok(denied.badge.classList.contains('is-error'));
  assert.match(denied.badge.title, /401/);

  const offline = await loadPage({config, respond: req => req.onerror()});
  assert.equal(offline.badge.textContent, '连不上');
  assert.ok(offline.badge.classList.contains('is-error'));
});

test('leaves unconfigured users at the Emby setup prompt without sending a request', async () => {
  const {requests, badge} = await loadPage({
    config: null,
    respond: () => assert.fail('unexpected request'),
  });
  assert.equal(requests.length, 0);
  assert.equal(badge.textContent, 'Emby 待配置');
  assert.ok(badge.classList.contains('is-setup'));
});

test('overlays the Emby result on poster frames in the list and detail view', async () => {
  for (const page of ['list', 'poster-detail']) {
    const {badge, placement, poster, head} = await loadPage({
      config: {url: 'https://media.example.test', key: 'test-key'},
      respond: req => req.onload({status: 200, response: {Items: [{Type: 'Movie', ProviderIds: {Tmdb: '286995'}}]}}),
      page,
    });
    assert.equal(placement, 'poster', page);
    assert.ok(badge.classList.contains('is-poster'), page);
    assert.equal(badge.classList.contains('is-detail'), page === 'poster-detail', page);
    assert.equal(poster.style.position, 'relative');
    assert.ok(poster.classList.contains('juhou-re0-emby-poster-found'), page);
    assert.equal(badge.textContent, '已入库');
    assert.ok(head.find(e => e.id === 'juhou-re0-emby-style'));
  }
});

test('filters out in-library cards when the only-missing switch is toggled', async () => {
  const {cards, bar, savedValues} = await loadPage({
    config: {url: 'https://media.example.test', key: 'test-key'},
    page: 'list',
    cardsData: [
      {id: '101', title: '已在库电影', type: 'movie'},
      {id: '202', title: '未入库电影', type: 'movie'},
    ],
    respond: req => {
      const id = new URL(req.url).searchParams.get('AnyProviderIdEquals');
      const items = id === 'tmdb.101' ? [{Type: 'Movie', ProviderIds: {Tmdb: '101'}}] : [];
      req.onload({status: 200, response: {Items: items}});
    },
  });

  assert.ok(bar);
  assert.equal(bar.classList.contains('juhou-re0-emby-hidden'), false);
  const stats = bar.find(e => e.classList.contains('juhou-re0-emby-bar-text'));
  const toggle = bar.find(e => e.classList.contains('juhou-re0-emby-switch-input'));
  assert.equal(stats.textContent, '在库 1 · 未入库 1');
  assert.equal(toggle.checked, false);
  assert.equal(cards[0].li.classList.contains('juhou-re0-emby-hidden'), false);
  assert.equal(cards[1].li.classList.contains('juhou-re0-emby-hidden'), false);

  // Turn switch ON -> hide in-library card container, keep missing card visible
  toggle.checked = true;
  toggle.dispatchEvent('change');
  assert.equal(savedValues.get('onlyMissing'), true);
  assert.equal(cards[0].li.classList.contains('juhou-re0-emby-hidden'), true);
  assert.equal(cards[1].li.classList.contains('juhou-re0-emby-hidden'), false);
  assert.equal(stats.textContent, '已隐藏 1 · 显示 1');

  // Turn switch OFF -> restore in-library card container
  toggle.checked = false;
  toggle.dispatchEvent('change');
  assert.equal(savedValues.get('onlyMissing'), false);
  assert.equal(cards[0].li.classList.contains('juhou-re0-emby-hidden'), false);
  assert.equal(cards[1].li.classList.contains('juhou-re0-emby-hidden'), false);
  assert.equal(stats.textContent, '在库 1 · 未入库 1');
});

test('honors persisted onlyMissing preference on initial page load', async () => {
  const {cards, bar} = await loadPage({
    config: {url: 'https://media.example.test', key: 'test-key'},
    onlyMissing: true,
    page: 'list',
    cardsData: [
      {id: '101', title: '已在库电影', type: 'movie'},
      {id: '202', title: '未入库电影', type: 'movie'},
    ],
    respond: req => {
      const id = new URL(req.url).searchParams.get('AnyProviderIdEquals');
      const items = id === 'tmdb.101' ? [{Type: 'Movie', ProviderIds: {Tmdb: '101'}}] : [];
      req.onload({status: 200, response: {Items: items}});
    },
  });

  const toggle = bar.find(e => e.classList.contains('juhou-re0-emby-switch-input'));
  assert.equal(toggle.checked, true);
  assert.equal(cards[0].li.classList.contains('juhou-re0-emby-hidden'), true);
  assert.equal(cards[1].li.classList.contains('juhou-re0-emby-hidden'), false);
});
