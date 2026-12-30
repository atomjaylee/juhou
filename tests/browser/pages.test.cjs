const {test, before, after} = require('node:test');
const assert = require('node:assert/strict');
const path = require('node:path');
const {chromium} = require('playwright');

let browser;
before(async () => { browser = await chromium.launch({channel: process.env.CHROME_CHANNEL}); });
after(async () => { await browser?.close(); });

const origin = 'https://juhou.test';
const fixtures = new Map([
  ['', 'main'], ['?simple', 'simple'], ['?tab=movies', 'movies'], ['?view=settings', 'settings'],
  ['?view=following', 'following'], ['?view=premieres', 'premieres'],
]);

async function open(t, query = '', width = 390, colorScheme = 'light') {
  const page = await browser.newPage({
    viewport: {width, height: 844}, hasTouch: width < 700, isMobile: width < 700,
    colorScheme, serviceWorkers: 'block', timezoneId: 'Asia/Shanghai',
  });
  const errors = [];
  page.on('pageerror', e => errors.push(e.message));
  page.on('console', m => { if (m.type() === 'error') errors.push(m.text()); });
  t.after(async () => {
    await page.close();
    assert.deepEqual(errors, []);
  });
  page.setDefaultTimeout(5000);
  await page.clock.setFixedTime(new Date('2026-12-30T10:00:00+08:00'));
  let revision = 1;
  await page.route('**/*', route => {
    const req = route.request();
    const url = new URL(req.url());
    if (req.method() !== 'GET') {
      errors.push('Unexpected write: ' + url.pathname);
      return route.abort();
    }
    if (url.hostname === 'fonts.loli.net') return route.fulfill({contentType: 'text/css', body: ''});
    if (req.resourceType() === 'image') return route.fulfill({
      contentType: 'image/svg+xml',
      body: '<svg xmlns="http://www.w3.org/2000/svg" width="420" height="630"><rect width="420" height="630" fill="#a8c2cd"/></svg>',
    });
    if (url.origin !== origin) return route.abort();
    if (url.pathname === '/' && fixtures.has(url.search)) {
      return route.fulfill({path: path.join(process.env.PAGE_FIXTURES, fixtures.get(url.search) + '.html')});
    }
    if (url.pathname === '/refresh') {
      return route.fulfill({json: {running: false, revision, next_seconds: 1, wait_seconds: 0}});
    }
    if (/^\/[\w./-]+\.(js|css|woff2)$/.test(url.pathname)) return route.fulfill({path: 'web' + url.pathname});
    return route.fulfill({json: {}});
  });
  await page.goto(origin + '/' + query);
  assert.equal(page.url(), origin + '/' + query);
  assert.match(await page.title(), /追光/);
  await page.locator('main h1').waitFor();
  await page.waitForFunction(() => window.juhouNavigate && document.querySelector('[data-refresh-state="ready"]'));
  const update = async () => {
    revision++;
    await page.waitForResponse(async r => r.url().startsWith(origin + '/refresh?') && (await r.json()).revision === revision);
    await page.locator('[data-apply-update]').waitFor();
  };
  return {page, update};
}

for (const query of ['', '?tab=movies']) {
  test('入库标记位于已加载的海报上方 ' + query, async t => {
    const {page} = await open(t, query);
    await page.waitForFunction(() => document.querySelector('.card-picture img')?.naturalWidth);
    const badge = page.locator('.inlib-badge').first();
    assert.equal(await page.locator('.inlib-badge').count(), 8);
    assert.ok(await badge.evaluate(el => {
      const rect = el.getBoundingClientRect();
      const parent = el.parentElement.getBoundingClientRect();
      return rect.width >= 20 && rect.top - parent.top <= 12 && parent.right - rect.right <= 12 &&
        el.contains(document.elementFromPoint(rect.x + rect.width / 2, rect.y + rect.height / 2));
    }));
  });
}

test('窄屏搜索图标和触控区域', async t => {
  const {page} = await open(t);
  for (const query of ['', '?simple']) {
    if (query) await page.goto(origin + '/' + query);
    for (const width of [320, 375, 390, 430, 640, 680]) {
      await page.setViewportSize({width, height: 844});
      const trigger = page.locator('.cmd-trigger');
      assert.ok((await trigger.locator('svg').boundingBox()).width >= 14, '图标宽度 @' + width);
      const box = await trigger.boundingBox();
      assert.ok(box.height >= 44 && box.width >= 44);
      assert.ok(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth));
    }
  }
  await page.locator('.cmd-trigger').tap();
  await page.locator('#cmd-modal[open]').waitFor();
});

test('排期更新保留详情和筛选词，手动应用后保留筛选结果', async t => {
  const {page, update} = await open(t);
  const search = page.locator('[data-grid-search]');
  await search.fill('示例作品1');
  await page.locator('.card-picture:visible').first().click();
  await page.locator('#detail-modal[open]').waitFor();
  await update();
  assert.ok(await page.locator('#detail-modal').isVisible());
  assert.equal(await search.inputValue(), '示例作品1');
  await page.keyboard.press('Escape');
  await page.locator('[data-apply-update]').click();
  await page.locator('[data-apply-update]').waitFor({state: 'hidden'});
  assert.equal(await search.inputValue(), '示例作品1');
  assert.equal(await page.locator('.card:visible').count(), 11);
});

test('排期更新不会重建设置表单', async t => {
  const {page} = await open(t, '?view=settings');
  const input = page.locator('#tmdb-token-input');
  await input.fill('unsaved');
  await page.route('**/refresh?*', r => r.fulfill({json: {revision: 2, next_seconds: 25, wait_seconds: 0}}));
  await page.waitForFunction(() => document.querySelector('.refresh-countdown').textContent === '0:25');
  await page.waitForTimeout(500);
  assert.equal(await input.inputValue(), 'unsaved');
});

test('返回逐层关闭弹窗，正常关闭不额外占用返回记录', async t => {
  const {page} = await open(t);
  await page.locator('.mobile-tabbar a[href="/?tab=movies"]').click();
  await page.locator('.film-card .card-picture').first().click();
  await page.locator('#detail-modal[open]').waitFor();
  await page.evaluate(() => document.querySelector('#confirm-modal').showModal());
  await page.goBack();
  await page.locator('#confirm-modal').waitFor({state: 'hidden'});
  assert.ok(await page.locator('#detail-modal').isVisible());
  await page.goBack();
  await page.locator('#detail-modal').waitFor({state: 'hidden'});
  assert.equal(page.url(), origin + '/?tab=movies');
  await page.locator('.cmd-trigger').click();
  await page.locator('#cmd-modal[open]').waitFor();
  await page.keyboard.press('Escape');
  await page.waitForFunction(() => !document.querySelector('dialog[open]') && !history.state?.modalDepth);
  await page.goBack();
  await page.locator('.drama-calendar').waitFor();
});

test('长列表经过短页面后恢复位置和搜索', async t => {
  const {page} = await open(t);
  await page.locator('[data-grid-search]').fill('示例');
  await page.evaluate(() => scrollTo({top: 1800, behavior: 'instant'}));
  await page.locator('.mobile-tabbar a[href="/?view=following"]').click();
  await page.locator('.following-groups').waitFor();
  await page.goBack();
  await page.locator('.drama-calendar').waitFor();
  assert.equal(await page.evaluate(() => scrollY), 1800);
  assert.equal(await page.locator('[data-grid-search]').inputValue(), '示例');
});

test('空闲时自动更新，响应到达前开始输入则保留原页面', async t => {
  const {page} = await open(t);
  const main = await page.locator('main').elementHandle();
  let revision = 2;
  await page.route('**/refresh?*', r => r.fulfill({json: {revision, next_seconds: 1, wait_seconds: 0}}));
  await page.waitForFunction(el => !el.isConnected, main);
  await page.route(origin + '/', async r => {
    await page.locator('[data-grid-search]').fill('示例作品2');
    await r.fallback();
  });
  revision++;
  await page.locator('[data-apply-update]').waitFor();
  assert.equal(await page.locator('[data-grid-search]').inputValue(), '示例作品2');
  assert.equal(await page.locator('.card:visible').count(), 11);
});
