import {actions} from './state.js';
import {showToast, confirmAction, isEmbyConfigured, postMPJSON} from './utils.js';

export function initSettingsHandlers() {
  for (const b of document.querySelectorAll('[data-theme-toggle]')) {
    b.setAttribute('aria-pressed', String(document.documentElement.dataset.theme === 'dark'));
  }
}

const actorModal = document.getElementById('actor-modal');
const actorModalFrame = document.getElementById('actor-modal-frame');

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
    const labelEl = embyRecentBtn.querySelector('strong') || embyRecentBtn;
    const orig = labelEl.textContent;
    labelEl.textContent = '核对中…';
    try {
      const res = await postMPJSON('/api/emby/sync', {});
      if (!res.ok) throw new Error(res.data.error || 'Emby 核对失败');
      showToast(res.data.pending ? 'Emby 仍在后台核对，请稍后查看' : `已核对 Emby 最新入库 · 电影 ${res.data.movie_count ?? 0} 部`);
      await actions.navigateTo(location.href, false);
    } catch (err) {
      embyRecentBtn.disabled = false;
      labelEl.textContent = orig;
      showToast(err.message || '核对失败');
    }
    return;
  }

  const syncBtn = e.target.closest('[data-mp-sync-btn]');
  if (syncBtn) {
    syncBtn.disabled = true;
    const labelEl = syncBtn.querySelector('strong') || syncBtn;
    const orig = labelEl.textContent;
    labelEl.textContent = '同步中…';
    try {
      const mpRes = await postMPJSON('/api/mp/sync', {});
      if (!mpRes.ok) throw new Error(mpRes.data.error || 'MoviePilot 同步失败');
      const embyRes = isEmbyConfigured() ? await postMPJSON('/api/emby/sync', {}) : null;
      let msg = `同步完成 · ${mpRes.data.sub_count ?? 0} 条订阅`;
      if (embyRes) {
        if (embyRes.data.pending) {
          msg += ' · Emby 仍在后台核对';
        } else if (embyRes.ok) {
          msg += ` · Emby ${embyRes.data.series_count ?? 0} 剧 / ${embyRes.data.movie_count ?? 0} 影`;
        } else {
          msg += `（Emby 同步出错: ${embyRes.data.error || '失败'}）`;
        }
      }
      showToast(msg);
      await actions.navigateTo(location.href, false);
    } catch (err) {
      syncBtn.disabled = false;
      labelEl.textContent = orig;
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
    for (const b of document.querySelectorAll('[data-theme-toggle]')) {
      b.setAttribute('aria-pressed', String(next === 'dark'));
    }
    if (actorModal?.open && actorModalFrame?.contentDocument?.documentElement) {
      actorModalFrame.contentDocument.documentElement.dataset.theme = next;
    }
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
      await actions.navigateTo(location.href, false);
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
      await actions.navigateTo(location.href, false);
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
      await actions.navigateTo(location.href, false);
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
      await actions.navigateTo(location.href, false);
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
      await actions.navigateTo(location.href, false);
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
      await actions.navigateTo(location.href, false);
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
      if (data.status === 'pending') {
        showToast('Emby 设置已保存，正在后台同步');
      } else if (data.status === 'error' && data.last_error) {
        if (feedback) {
          feedback.hidden = false;
          feedback.className = 'mp-setup-feedback is-error';
          feedback.textContent = `已保存设置，但同步出错：${data.last_error}`;
        }
        showToast('Emby 设置已保存，同步遇到错误');
      } else {
        showToast(`已连接 Emby · 剧集 ${data.series_count ?? 0} 部`);
        await actions.navigateTo(location.href, false);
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
      await actions.navigateTo(location.href, false);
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
