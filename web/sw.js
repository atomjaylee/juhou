const SW_VERSION = '__JUHOU_SW_VERSION__';
const STATIC_CACHE = `juhou-static-${SW_VERSION}`;
const POSTER_CACHE = `juhou-posters-${SW_VERSION}`;
const MAX_POSTER_ENTRIES = 240;

const PRECACHE_URLS = [
  '/manifest.webmanifest',
  '/drama-mark.svg',
  '/apple-touch-icon.png',
  '/favicon.ico',
  '/fonts/source-serif-4-latin.woff2',
  '/fonts/plus-jakarta-sans-latin.woff2',
];

const BYPASS_PREFIXES = ['/api/', '/prefs', '/refresh', '/search', '/upcoming', '/login', '/logout', '/healthz', '/readyz'];
const STATIC_PREFIXES = ['/fonts/', '/logos/', '/js/'];
const STATIC_EXACT = new Set([
  '/style.css',
  '/showtime.css',
  '/actor.css',
  '/posters.js',
  '/refresh.js',
  '/app.js',
  '/actor.js',
  '/drama-mark.svg',
  '/apple-touch-icon.png',
  '/favicon.ico',
  '/manifest.webmanifest',
]);

const OFFLINE_HTML = `<!doctype html>
<html lang="zh-CN">
<head>
  <meta charset="utf-8">
  <meta name="viewport" content="width=device-width, initial-scale=1">
  <title>追光 · 当前离线</title>
  <style>
    :root { --bg: #FAF9F5; --surface: #FFFFFF; --fg: #141413; --muted: #6B6A65; --border: #E6E4DC; --accent: #C95B34; }
    @media (prefers-color-scheme: dark) {
      :root { --bg: #161615; --surface: #20201E; --fg: #F2F0EA; --muted: #A19E95; --border: #31302C; }
    }
    * { box-sizing: border-box; }
    body { margin: 0; min-height: 100vh; display: grid; place-items: center; padding: 24px; background: var(--bg); color: var(--fg); font-family: -apple-system, BlinkMacSystemFont, "PingFang SC", "Helvetica Neue", sans-serif; }
    .card { width: 100%; max-width: 360px; padding: 28px 24px; border-radius: 16px; background: var(--surface); border: 1px solid var(--border); text-align: center; }
    h1 { margin: 0 0 8px; font-size: 18px; }
    p { margin: 0 0 18px; font-size: 13.5px; line-height: 1.55; color: var(--muted); }
    button { appearance: none; border: 0; border-radius: 999px; padding: 9px 20px; background: var(--accent); color: #fff; font-size: 13.5px; font-weight: 600; cursor: pointer; }
  </style>
</head>
<body>
  <main class="card">
    <h1>追光暂时无法连接</h1>
    <p>当前网络不可用或本地服务正在重启，恢复连接后点击下方按钮重新加载。</p>
    <button type="button" onclick="location.reload()">重新加载</button>
  </main>
</body>
</html>`;

self.addEventListener('install', (event) => {
  event.waitUntil(
    caches.open(STATIC_CACHE)
      .then((cache) => Promise.allSettled(PRECACHE_URLS.map((url) => cache.add(url))))
      .then(() => self.skipWaiting())
  );
});

self.addEventListener('activate', (event) => {
  event.waitUntil(
    caches.keys()
      .then((keys) => Promise.all(
        keys
          .filter((key) => key.startsWith('juhou-') && key !== STATIC_CACHE && key !== POSTER_CACHE)
          .map((key) => caches.delete(key))
      ))
      .then(() => self.clients.claim())
  );
});

self.addEventListener('message', (event) => {
  if (event.data && event.data.type === 'SKIP_WAITING') {
    self.skipWaiting();
  }
});

function isBypassPath(pathname) {
  if (pathname === '/sw.js') return true;
  return BYPASS_PREFIXES.some((prefix) => pathname === prefix || pathname.startsWith(prefix));
}

function isStaticAsset(pathname) {
  if (STATIC_EXACT.has(pathname)) return true;
  return STATIC_PREFIXES.some((prefix) => pathname.startsWith(prefix));
}

async function trimCache(cacheName, maxEntries) {
  const cache = await caches.open(cacheName);
  const keys = await cache.keys();
  if (keys.length <= maxEntries) return;
  const excess = keys.length - maxEntries;
  await Promise.all(keys.slice(0, excess).map((key) => cache.delete(key)));
}

async function cacheFirst(request, cacheName, maxEntries = 0) {
  const cache = await caches.open(cacheName);
  const cached = await cache.match(request);
  if (cached) return cached;
  const response = await fetch(request);
  if (response && response.ok && response.type === 'basic') {
    await cache.put(request, response.clone());
    if (maxEntries > 0) void trimCache(cacheName, maxEntries);
  }
  return response;
}

async function staleWhileRevalidate(request, cacheName) {
  const cache = await caches.open(cacheName);
  const cached = await cache.match(request);
  const networkPromise = fetch(request)
    .then((response) => {
      if (response && response.ok && response.type === 'basic') {
        void cache.put(request, response.clone());
      }
      return response;
    })
    .catch(() => null);
  return cached || (await networkPromise) || new Response('', {status: 504});
}

self.addEventListener('fetch', (event) => {
  if (SW_VERSION === 'dev') return;
  const {request} = event;
  if (request.method !== 'GET') return;

  const url = new URL(request.url);
  if (url.origin !== self.location.origin) return;
  if (isBypassPath(url.pathname)) return;

  if (request.mode === 'navigate') {
    event.respondWith(
      fetch(request).catch(() => new Response(OFFLINE_HTML, {
        status: 503,
        headers: {'Content-Type': 'text/html; charset=utf-8'},
      }))
    );
    return;
  }

  if (url.pathname === '/img') {
    event.respondWith(cacheFirst(request, POSTER_CACHE, MAX_POSTER_ENTRIES));
    return;
  }

  if (isStaticAsset(url.pathname)) {
    const immutable = url.searchParams.has('v') || url.pathname.startsWith('/fonts/') || url.pathname.startsWith('/logos/');
    event.respondWith(
      immutable
        ? cacheFirst(request, STATIC_CACHE)
        : staleWhileRevalidate(request, STATIC_CACHE)
    );
  }
});
