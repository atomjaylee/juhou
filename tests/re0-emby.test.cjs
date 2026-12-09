const assert = require('node:assert/strict');
const {readFileSync} = require('node:fs');
const {join} = require('node:path');
const {test} = require('node:test');
const {runInNewContext} = require('node:vm');

const script = readFileSync(join(__dirname, '../web/js/re0-emby.user.js'), 'utf8');

async function loadDetail(config, respond, page = 'detail') {
  const requests = [];
  const badge = {style: {}, setAttribute() {}};
  let placement;
  const heading = {textContent: '整容日记', after(element) { assert.equal(element, badge); placement = 'title'; }};
  const poster = {tagName: 'DIV', style: {}, append(element) { assert.equal(element, badge); placement = 'poster'; }};
  const card = {
    href: 'https://re0.me/tmdb/movie/286995',
    querySelector(selector) {
      if (selector.includes('MediaCard_poster__')) return poster;
      return selector.startsWith('h3') ? heading : null;
    },
  };
  const hero = {
    querySelector(selector) {
      if (selector.includes('Poster_poster__')) return poster;
      return selector === 'h1' ? heading : null;
    },
  };
  runInNewContext(script, {
    URL, URLSearchParams, setTimeout, clearTimeout,
    getComputedStyle: () => ({position: 'static'}),
    GM_getValue(key) {
      assert.equal(key, 'emby');
      return config;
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
      body: {},
      createElement: () => badge,
      querySelectorAll: () => page === 'list' ? [card] : [],
      querySelector(selector) {
        if (page === 'poster-detail' && selector.includes('MediaInfo_hero__')) return hero;
        return page !== 'list' && selector === 'main h1' ? heading : null;
      },
    },
    location: new URL(page === 'list' ? 'https://re0.me/movie' : 'https://re0.me/tmdb/movie/286995'),
    window: {addEventListener() {}},
  });
  await new Promise(setImmediate);
  return {requests, badge, placement, poster};
}

test('queries the configured Emby API directly using the work ID', async () => {
  const {requests, badge} = await loadDetail({url: 'https://media.example.test/server/web/index.html#!/home', key: 'test-key'},
    (req) => req.onload({status: 200, response: {Items: [{Type: 'Movie', ProviderIds: {Tmdb: '286995'}}]}}));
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
  assert.equal(badge.textContent, 'Emby 已入库');
});

test('tries the root API on 404 and distinguishes access failure from a missing work', async () => {
  const config = {url: 'http://localhost:8096', key: 'test-key'};
  const result = await loadDetail(config, (req, count) => {
    req.onload(count === 1 ? {status: 404} : {status: 200, response: {Items: []}});
  });
  assert.deepEqual(result.requests.map(req => new URL(req.url).pathname), ['/emby/Items', '/Items']);
  assert.equal(result.badge.textContent, 'Emby 未查到');

  const denied = await loadDetail(config, (req) => req.onload({status: 401}));
  assert.equal(denied.badge.textContent, 'Emby 鉴权失败');
  assert.match(denied.badge.title, /401/);
  const offline = await loadDetail(config, (req) => req.onerror());
  assert.equal(offline.badge.textContent, 'Emby 连不上');
});

test('leaves unconfigured users at the Emby setup prompt without sending a request', async () => {
  const {requests, badge} = await loadDetail(null, () => assert.fail('unexpected request'));
  assert.equal(requests.length, 0);
  assert.equal(badge.textContent, 'Emby 待配置');
});

test('overlays the Emby result on poster frames in the list and detail view', async () => {
  for (const page of ['list', 'poster-detail']) {
    const {badge, placement, poster} = await loadDetail({url: 'https://media.example.test', key: 'test-key'},
      (req) => req.onload({status: 200, response: {Items: [{Type: 'Movie', ProviderIds: {Tmdb: '286995'}}]}}), page);
    assert.equal(placement, 'poster', page);
    assert.match(badge.style.cssText, /position:absolute/);
    assert.equal(poster.style.position, 'relative');
    assert.equal(badge.textContent, 'Emby 已入库');
  }
});
