const assert = require('node:assert/strict');
const {readFileSync} = require('node:fs');
const {join} = require('node:path');
const {test} = require('node:test');
const {runInNewContext} = require('node:vm');

const script = readFileSync(join(__dirname, '../web/js/re0-emby.user.js'), 'utf8');

async function loadDetail(config, respond) {
  const requests = [];
  const badge = {style: {}, setAttribute() {}};
  const heading = {textContent: '整容日记', after(element) { assert.equal(element, badge); }};
  runInNewContext(script, {
    URL, URLSearchParams, setTimeout, clearTimeout,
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
    IntersectionObserver: class {},
    MutationObserver: class { observe() {} },
    document: {
      body: {},
      createElement: () => badge,
      querySelectorAll: () => [],
      querySelector: (selector) => selector === 'main h1' ? heading : null,
    },
    location: new URL('https://re0.me/tmdb/movie/286995'),
    window: {addEventListener() {}},
  });
  await new Promise(setImmediate);
  return {requests, badge};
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
