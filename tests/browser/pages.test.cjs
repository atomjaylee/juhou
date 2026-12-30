const {test, before, after} = require('node:test');
const assert = require('node:assert/strict');
const path = require('node:path');
const {chromium} = require('playwright');

let browser;
before(async () => { browser = await chromium.launch({channel: process.env.CHROME_CHANNEL}); });
after(async () => { await browser?.close(); });

const origin = 'https://juhou.test';
const fixtures = new Map([
  ['', 'main'], ['?simple', 'simple'], ['?alert', 'alert'], ['?tab=movies', 'movies'], ['?view=settings', 'settings'],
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

test('手机首屏、筛选面板、返回和跨尺寸切换', async t => {
  const {page, update} = await open(t);
  const first = page.locator('.card-picture').first();
  const trigger = page.locator('[data-filter-open]');
  const sheet = page.locator('#filter-sheet');
  await page.evaluate(() => document.fonts.ready);
  await page.waitForFunction(() => document.querySelector('.card-picture').getBoundingClientRect().top <= 250);
  assert.ok((await first.boundingBox()).y <= 250);
  await trigger.tap();
  await sheet.locator('[data-hide-emby-toggle]').tap();
  assert.equal(await page.locator('.card:visible').count(), 42);
  await update();
  assert.ok(await sheet.isVisible());
  await page.goBack();
  await sheet.waitFor({state: 'hidden'});
  assert.match(await trigger.innerText(), /1/);
  await trigger.tap();
  await sheet.locator('[data-filter-reset]').tap();
  assert.equal(await page.locator('.card:visible').count(), 50);
  await sheet.locator('[data-filter-done]').tap();
  await trigger.tap();
  await page.setViewportSize({width: 1440, height: 900});
  await page.locator('main [data-hide-emby-toggle]').waitFor();
  assert.ok(await sheet.isHidden());
  await page.locator('main [data-hide-emby-toggle]').click();
  assert.equal(await page.locator('.card:visible').count(), 42);
});

test('新剧日期按可见数量排版且筛选后保持顺序', async t => {
  const {page} = await open(t, '?view=premieres');
  const groups = page.locator('.premiere-group:visible');
  for (const width of [320, 390, 1440]) {
    await page.setViewportSize({width, height: 844});
    const a = await groups.nth(0).boundingBox();
    const b = await groups.nth(1).boundingBox();
    assert.equal(a.y, b.y);
    assert.ok(b.x > a.x);
    assert.ok(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth));
  }
  await page.locator('[data-grid-search]').fill('爱奇艺');
  assert.equal(await groups.count(), 2);
  assert.equal((await groups.first().boundingBox()).y, (await groups.last().boundingBox()).y);
  await page.locator('[data-grid-search]').fill('不存在');
  assert.ok(await page.locator('.filter-empty').isVisible());
});

test('电影短日期保留跨年信息，排序和分段按钮可用', async t => {
  const {page} = await open(t, '?tab=movies');
  const sub = page.locator('.film-sub');
  assert.match(await sub.first().innerText(), /今天/);
  assert.match(await sub.nth(1).innerText(), /2027/);
  await page.locator('[data-filter-open]').tap();
  await page.locator('#filter-sheet [data-movie-sort]').selectOption('rating');
  await page.locator('#filter-sheet [data-stage-filter="upcoming"]').tap();
  await page.locator('[data-filter-done]').tap();
  assert.ok(await page.locator('.filter-empty').isVisible());
  await page.setViewportSize({width: 1440, height: 900});
  await page.locator('[data-filter-reset]').click();
  assert.equal(await page.locator('[data-movie-sort]').inputValue(), 'date');
  assert.match(await sub.first().innerText(), /2026年12月30日/);
  for (const url of ['?tab=movies', '?view=following']) {
    await page.goto(origin + '/' + url);
    assert.ok(await page.locator('.filter-bar__seg-pills').evaluate(el =>
      el.getBoundingClientRect().right - el.lastElementChild.getBoundingClientRect().right < 8));
  }
});

for (const theme of ['light', 'dark']) {
  test('卡片副标题对比度和触控区域 ' + theme, async t => {
    const {page} = await open(t, '', 320, theme);
    const contrast = await page.locator('.card-sub').first().evaluate(el => {
      const luminance = color => color.match(/\d+/g).slice(0, 3).map(n => n / 255)
        .reduce((sum, x, i) => sum + [0.2126, 0.7152, 0.0722][i] *
          (x <= 0.04045 ? x / 12.92 : ((x + 0.055) / 1.055) ** 2.4), 0);
      const a = luminance(getComputedStyle(el).color);
      const b = luminance(getComputedStyle(document.body).backgroundColor);
      return (Math.max(a, b) + 0.05) / (Math.min(a, b) + 0.05);
    });
    assert.ok(contrast >= 4.5, String(contrast));
    for (const selector of ['.theme-toggle', '.refresh-button', '.calendar-strip a', '[data-filter-open]', '.search-input']) {
      assert.ok((await page.locator(selector).first().boundingBox()).height >= 44, selector);
    }
    await page.locator('[data-filter-open]').tap();
    assert.ok((await page.locator('#filter-sheet .facet-pill').first().boundingBox()).height >= 44);
  });
}

test('服务异常与待更新提示并存时，导航和搜索互不遮挡', async t => {
  const {page, update} = await open(t, '?alert');
  await page.locator('[data-grid-search]').fill('作品');
  await update();
  await page.locator('.svc-alert-pill').waitFor();
  for (const width of [320, 390, 641, 681, 768, 960, 961, 1101, 1440]) {
    await page.setViewportSize({width, height: 844});
    assert.ok(await page.evaluate(() => {
      const box = selector => document.querySelector(selector).getBoundingClientRect();
      const end = Math.max(box('.brand img').right, box('.tabs a:last-child').right);
      return end <= box('.mast-right').left && box('.cmd-trigger svg').width >= 14 &&
        box('[data-apply-update]').right <= innerWidth;
    }), '顶部导航重叠 @' + width);
  }
});

test('订阅弹窗快速检索后，精确再搜在原结果上补充', async t => {
  const {page} = await open(t);
  const requests = [];
  let release;
  const held = new Promise(resolve => { release = resolve; });
  await page.route('**/api/mp/subscribe/preview-search', async route => {
    const body = route.request().postDataJSON();
    requests.push(body);
    const known = {site_name: '甲站', title: '示例作品 2026', page_url: 'https://a.test/1', seeders: 5};
    if (body.exact) {
      await held;
      return route.fulfill({contentType: 'application/x-ndjson', body: JSON.stringify({
        site_id: 1, results: [known, {site_name: '甲站', title: '别名资源', page_url: 'https://a.test/2', seeders: 9}],
      }) + '\n'});
    }
    return route.fulfill({contentType: 'application/x-ndjson', body: JSON.stringify({
      site_id: 1, results: [{...known, notes: ['年份待核对']}],
    }) + '\n'});
  });
  await page.route('**/api/mp/sites*', route => route.fulfill({json: {sites: [{id: 1, name: '甲站', is_active: true, enabled: true}]}}));
  await page.evaluate(async () => {
    const {openMPPreSubModal} = await import('/js/mp-presub.js');
    openMPPreSubModal({title: '示例作品', kind: 'movie', tmdbId: '7', year: '2026'}, null);
  });
  const chip = page.locator('#mp-presub-sites-list .mp-filter-chip').first();
  await chip.waitFor();
  if (await chip.getAttribute('aria-pressed') !== 'true') await chip.tap();
  await page.locator('#mp-presub-search-go').tap();
  const rows = page.locator('.mp-presub-torrent-row');
  await page.locator('.mp-torrent-tag.is-doubt', {hasText: '年份待核对'}).waitFor();
  assert.equal(await rows.count(), 1);

  await page.locator('#mp-presub-exact-go').tap();
  await page.locator('#mp-presub-exact-go', {hasText: '精确检索中'}).waitFor();
  assert.equal(await rows.count(), 1);
  release();
  await page.locator('#mp-presub-search-progress', {hasText: '新增 1 条'}).waitFor();
  assert.equal(await rows.count(), 2);
  assert.equal(await page.locator('.mp-torrent-tag.is-doubt').count(), 0);
  assert.deepEqual(requests.map(r => [r.exact, r.year, r.movie]), [[false, 2026, true], [true, 2026, true]]);
  assert.ok(await page.evaluate(() => {
    const dialog = document.getElementById('mp-presub-modal');
    return dialog.scrollWidth <= dialog.clientWidth;
  }));
  if (process.env.PRESUB_SHOT) await page.screenshot({path: process.env.PRESUB_SHOT});
});
