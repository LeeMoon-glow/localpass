document.addEventListener('DOMContentLoaded', () => {
  const statusDot = document.getElementById('status-dot');
  const statusText = document.getElementById('status-text');
  const descText = document.getElementById('desc-text');
  
  // 状态探测走 /api/status：它专门用来报健康状态，且不会返回任何密码。
  // （以前打 /api/passwords 只看状态码，既顺带拉了整库数据，也会在接口收紧后误判。）
  fetch('http://127.0.0.1:4848/api/status')
    .then(res => {
      if (!res.ok) throw new Error('Not ok');
      return res.json();
    })
    .then(st => {
      if (st.unlocked) {
        statusDot.className = 'status-indicator connected';
        statusText.textContent = '服务在线 / 已解锁';
        statusText.style.color = '#10b981';
      } else {
        throw new Error('locked');
      }
    })
    .catch(() => {
      statusDot.className = 'status-indicator locked';
      statusText.textContent = '未连接 / 客户端已锁定';
      statusText.style.color = '#ef4444';
      descText.textContent = '无法与桌面守护进程通信。请打开 LocalPass 桌面端并输入主密码解锁。';
    });

  // 启用/停用开关
  const toggle = document.getElementById('enable-toggle');
  chrome.storage.local.get('lp_enabled', (r) => {
    toggle.checked = r.lp_enabled !== false;
  });
  toggle.addEventListener('change', () => {
    chrome.storage.local.set({ lp_enabled: toggle.checked });
  });

  // 配对令牌：桌面端只接受带正确令牌的请求（挡住同机进程与网页）
  //
  // 已配对后界面不显示令牌的任何片段——弹窗随时会被截图，也不该成为抄走凭据的地方。
  // 完整值只存在 chrome.storage.local，仅 background.js 读来放请求头。
  const tokenPaired = document.getElementById('token-paired');
  const tokenState = document.getElementById('token-state');
  const tokenChange = document.getElementById('token-change');
  const tokenEditor = document.getElementById('token-editor');
  const tokenInput = document.getElementById('token-input');
  const tokenSave = document.getElementById('token-save');
  const tokenCancel = document.getElementById('token-cancel');
  const tokenHint = document.getElementById('token-hint');

  // 版本号显示出来，方便确认「浏览器加载的是不是刚更新的那一份」
  const extVersion = document.getElementById('ext-version');
  if (extVersion && chrome.runtime && chrome.runtime.getManifest) {
    extVersion.textContent = '插件版本 v' + chrome.runtime.getManifest().version;
  }

  const showPaired = (tok) => {
    tokenState.textContent = tok ? '已配对（令牌不在界面显示）' : '未配对';
    tokenPaired.style.display = 'block';
    tokenEditor.style.display = 'none';
    tokenInput.value = '';
    tokenCancel.style.display = 'none';
  };

  const showEditor = () => {
    tokenPaired.style.display = 'none';
    tokenEditor.style.display = 'block';
    tokenInput.value = '';
    tokenCancel.style.display = 'inline-block';
    tokenInput.focus();
  };

  let savedToken = '';

  chrome.storage.local.get('extension_token', (r) => {
    savedToken = (r.extension_token || '').trim();
    if (savedToken) {
      showPaired(savedToken);
      tokenHint.textContent = '已配对。桌面端重新生成过令牌的话，点「更换令牌」重新粘贴。';
    } else {
      tokenEditor.style.display = 'block';
      tokenCancel.style.display = 'none';
      tokenHint.textContent = '尚未配对：从桌面端「浏览器插件」页点「复制到剪贴板」，再粘贴到这里。';
    }
  });

  tokenChange.addEventListener('click', showEditor);

  tokenCancel.addEventListener('click', () => {
    if (savedToken) {
      showPaired(savedToken);
      tokenHint.textContent = '已配对。桌面端重新生成过令牌的话，点「更换令牌」重新粘贴。';
    } else {
      tokenEditor.style.display = 'block';
      tokenInput.value = '';
      tokenHint.textContent = '尚未配对：从桌面端「浏览器插件」页点「复制到剪贴板」，再粘贴到这里。';
    }
  });

  tokenSave.addEventListener('click', async () => {
    const tok = tokenInput.value.trim();
    if (!tok) {
      tokenHint.textContent = '令牌不能为空';
      return;
    }
    await chrome.storage.local.set({ extension_token: tok });
    savedToken = tok;
    tokenInput.value = ''; // 存完就不再留在 DOM 里
    showPaired(tok);
    tokenHint.textContent = '已保存，正在校验…';
    try {
      // 校验也交给后台：那里走加密通道，弹窗里不再出现带令牌的明文请求
      const res = await new Promise((resolve) =>
        chrome.runtime.sendMessage({ type: 'VERIFY_TOKEN' }, (r) => resolve(r || { success: false })));
      if (res.success) tokenHint.textContent = '已保存，令牌有效';
      else if (res.status === 401) tokenHint.textContent = '已保存，但未通过：令牌不对，或桌面端未解锁';
      else if (res.status === 403) tokenHint.textContent = '已保存，但来源被拒（请从扩展弹窗操作）';
      else if (res.status === 426 || /bad-enc|加密通道/.test(res.error || '')) {
        tokenHint.textContent = '已保存，但通信加密不匹配：请更新扩展与其后台脚本后重试';
      } else tokenHint.textContent = '已保存（' + (res.error || ('HTTP ' + res.status)) + '）';
    } catch {
      tokenHint.textContent = '已保存；桌面端未运行，启动后自动生效';
    }
  });

  // 同步状态：有暂存或最近失败才显示，正常时隐藏，别给用户添噪音。
  const syncBox = document.getElementById('sync-container');
  const queueCount = document.getElementById('queue-count');
  const syncError = document.getElementById('sync-error');
  const syncNow = document.getElementById('sync-now');

  const renderSync = () => {
    chrome.storage.local.get(['offline_queue', 'last_save_error'], (r) => {
      const n = (r.offline_queue || []).length;
      const err = (r.last_save_error || '').trim();
      if (n === 0 && !err) {
        syncBox.style.display = 'none';
        return;
      }
      syncBox.style.display = 'block';
      queueCount.textContent = String(n);
      if (err) {
        syncError.textContent = '最近一次保存未成功：' + err;
        syncError.style.display = 'block';
      } else {
        syncError.style.display = 'none';
      }
      syncNow.style.display = n > 0 ? 'block' : 'none';
    });
  };
  renderSync();

  syncNow.addEventListener('click', () => {
    syncNow.disabled = true;
    syncNow.textContent = '同步中…';
    chrome.runtime.sendMessage({ type: 'SYNC_OFFLINE' }, () => {
      syncNow.disabled = false;
      syncNow.textContent = '立即重试';
      renderSync();
    });
  });

  // 手动保存当前页面：页面内的确认卡片可能被站点样式或标签切换挡住，
  // 这条路径由用户主动触发，一定能拿到结果反馈。
  const saveBtn = document.getElementById('save-page');
  const saveHint = document.getElementById('save-page-hint');
  const say = (text, bad) => {
    saveHint.textContent = text;
    saveHint.style.display = text ? 'block' : 'none';
    saveHint.style.color = bad ? '#b91c1c' : '#15803d';
  };

  saveBtn.addEventListener('click', async () => {
    saveBtn.disabled = true;
    const label = saveBtn.textContent;
    saveBtn.textContent = '读取页面中…';
    say('', false);
    try {
      const [tab] = await chrome.tabs.query({ active: true, currentWindow: true });
      if (!tab || !tab.id) throw new Error('拿不到当前标签页');
      if (/^(chrome|edge|about|chrome-extension):/i.test(tab.url || '')) {
        throw new Error('当前页不支持读取（浏览器内部页面）');
      }

      // allFrames：路由器 / 企业后台的登录表单常常嵌在 iframe 里，
      // 只查主框架会得到「没找到已填写的密码框」这种假阴性。
      const frames = await chrome.scripting.executeScript({
        target: { tabId: tab.id, allFrames: true },
        func: () => {
          const all = Array.from(document.querySelectorAll('input'));
          const pws = all.filter(e => (e.type || '').toLowerCase() === 'password' && e.value);
          if (pws.length === 0) {
            return { found: false, inputs: all.length, passwords: 0, frameUrl: location.href };
          }
          const pw = pws[pws.length - 1];
          let username = '';
          for (const el of all) {
            const t = (el.type || 'text').toLowerCase();
            if (t !== 'text' && t !== 'email' && t !== 'tel') continue;
            if (!el.value || !el.value.trim()) continue;
            if (el.compareDocumentPosition(pw) & Node.DOCUMENT_POSITION_FOLLOWING) username = el.value.trim();
          }
          return { found: true, username, password: pw.value, url: location.href, title: document.title };
        }
      });

      // 多个 frame 都有密码框时，取第一个「真的抓到值」的
      const hit = (frames || []).map(f => f && f.result).find(r => r && r.found && r.password);
      let cred = hit;
      let fromPending = false;

      // 登录成功后内网后台会整页重载，密码框已被清空 —— 这时页面里查不到，
      // 但内容脚本在点登录那一刻已经把它暂存在 sessionStorage 里，从那儿取。
      if (!cred) {
        const pending = await new Promise((res) =>
          chrome.tabs.sendMessage(tab.id, { type: 'LP_TAKE_PENDING' }, (r) => res(r || null)));
        if (pending && pending.cred && pending.cred.password) {
          cred = pending.cred;
          fromPending = true;
        }
      }

      if (!cred || !cred.password) {
        const scanned = (frames || []).length;
        const inputs = (frames || []).reduce((n, f) => n + ((f && f.result && f.result.inputs) || 0), 0);
        throw new Error('没找到账号密码（扫描 ' + scanned + ' 个框架，共 ' + inputs + ' 个输入框，也没有登录暂存）：请先在页面上填好再点保存');
      }

      const payload = {
        id: crypto.randomUUID(),
        type: 'password',
        title: cred.title || cred.url,
        url: cred.url,
        username: cred.username || '',
        password: cred.password
      };
      const out = await new Promise((resolve) =>
        chrome.runtime.sendMessage({ type: 'SAVE_PASSWORD', payload }, (r) => resolve(r))
      );

      if (out && out.success && !out.offline) {
        let hostLabel = '';
        try { hostLabel = cred.url ? new URL(cred.url).host : new URL(tab.url).host; } catch (e) { hostLabel = ''; }
        say('已保存：' + (cred.username || '无账号名') + (hostLabel ? ' @ ' + hostLabel : '') +
          (fromPending ? '（取自登录暂存）' : ''), false);
        if (fromPending) {
          chrome.tabs.sendMessage(tab.id, { type: 'LP_CLEAR_PENDING' }, () => void chrome.runtime.lastError);
        }
        renderSync();
      } else if (out && out.success && out.offline) {
        say('已暂存：' + (out.reason || '桌面端暂不可用'), true);
        renderSync();
      } else {
        say('保存失败：' + ((out && out.error) || '未收到桌面端响应'), true);
      }
    } catch (e) {
      say(String(e && e.message ? e.message : e), true);
    } finally {
      saveBtn.disabled = false;
      saveBtn.textContent = label;
    }
  });

  // ---------- 诊断：把「为什么这个站点存不进去」变成一条可粘贴的结论 ----------
  const diagRun = document.getElementById('diag-run');
  const diagCopy = document.getElementById('diag-copy');
  const diagOut = document.getElementById('diag-out');

  const askPage = (tabId) => new Promise((resolve) => {
    chrome.tabs.sendMessage(tabId, { type: 'LP_DIAG' }, (r) => {
      resolve(r || { injected: false, error: (chrome.runtime.lastError || {}).message || 'no-answer' });
    });
  });

  const apiJson = async (path) => {
    const tok = (await chrome.storage.local.get('extension_token')).extension_token || '';
    const res = await fetch('http://127.0.0.1:4848' + path, {
      headers: tok ? { 'X-LocalPass-Token': tok } : {},
    });
    return { status: res.status, body: await res.text().catch(() => '') };
  };

  diagRun.addEventListener('click', async () => {
    diagRun.disabled = true;
    diagRun.textContent = '诊断中…';
    const lines = [];
    try {
      const [tab] = await chrome.tabs.query({ active: true, currentWindow: true });
      const host = tab && tab.url ? new URL(tab.url).hostname : '';
      lines.push('插件版本: ' + chrome.runtime.getManifest().version);
      lines.push('当前页: ' + (tab ? tab.url : '?').slice(0, 100));
      lines.push('主机: ' + (host || '?'));

      // 1) 内容脚本在不在
      const pg = tab && tab.id ? await askPage(tab.id) : { injected: false };
      lines.push('内容脚本: ' + (pg.injected ? '已注入（' + pg.frame + ' 框架）' : '未响应 ' + (pg.error || '')) +
        (pg.injected ? '，密码框 ' + pg.passwordFields + ' 个（已填 ' + pg.filledPassword + ' 个），form ' + pg.forms + ' 个' : ''));
      if (pg.injected) {
        lines.push('捕获状态: ' + (pg.lastCaptureAgo == null ? '尚未捕获' : Math.round(pg.lastCaptureAgo / 1000) + ' 秒前捕获过') +
          '，暂存 ' + (pg.pending ? '有' : '无') + '，容器 ' + pg.scopeTag);
      }

      // 2) 直接数一遍所有框架里的密码框（绕过内容脚本，判断是页面结构问题还是注入问题）
      let frameInputs = 0, framePw = 0, framePwFilled = 0;
      if (tab && tab.id) {
        try {
          const frames = await chrome.scripting.executeScript({
            target: { tabId: tab.id, allFrames: true },
            func: () => {
              const ins = Array.from(document.querySelectorAll('input'));
              const pws = ins.filter(e => (e.type || '').toLowerCase() === 'password');
              return { inputs: ins.length, pw: pws.length, filled: pws.filter(e => e.value).length };
            },
          });
          for (const f of frames || []) {
            const r = f && f.result; if (!r) continue;
            frameInputs += r.inputs; framePw += r.pw; framePwFilled += r.filled;
          }
        } catch (e) {
          lines.push('跨框架扫描失败: ' + String(e && e.message ? e.message : e));
        }
      }
      lines.push('跨框架扫描: 输入框 ' + frameInputs + ' 个，密码框 ' + framePw + ' 个（已填 ' + framePwFilled + ' 个）');

      // 3) 桌面端连接与令牌
      try {
        const st = await apiJson('/api/status');
        lines.push('桌面端: HTTP ' + st.status + ' ' + st.body.slice(0, 80));
      } catch (e) {
        lines.push('桌面端: 连不上（' + String(e && e.message ? e.message : e) + '）');
      }

      // 4) 该站点下已有哪些条目（用扩展同一套鉴权查）
      const q = await new Promise((resolve) =>
        chrome.runtime.sendMessage({ type: 'FETCH_PASSWORDS', domain: host }, (r) => resolve(r)));
      if (q && q.success) {
        lines.push('库中该站点条目: ' + (q.data || []).length + ' 条' +
          ((q.data || []).length ? '（账号: ' + q.data.map(x => x.username || '无账号名').join(' / ') + '）' : ''));
      } else {
        lines.push('库中该站点条目: 查询失败（' + ((q && q.error) || '无响应') + '）');
      }

      const st2 = await chrome.storage.local.get(['offline_queue', 'last_save_error']);
      lines.push('待写入暂存: ' + ((st2.offline_queue || []).length) + ' 条' +
        (st2.last_save_error ? '，最近错误: ' + st2.last_save_error : ''));
    } catch (e) {
      lines.push('诊断出错: ' + String(e && e.message ? e.message : e));
    }
    diagOut.textContent = lines.join('\n');
    diagOut.style.display = 'block';
    diagCopy.style.display = 'inline-block';
    diagRun.disabled = false;
    diagRun.textContent = '重新诊断';
  });

  diagCopy.addEventListener('click', async () => {
    const text = diagOut.textContent || '';
    try {
      await navigator.clipboard.writeText(text);
      diagCopy.textContent = '已复制';
    } catch (e) {
      const r = document.createRange();
      r.selectNodeContents(diagOut);
      const sel = window.getSelection();
      sel.removeAllRanges();
      sel.addRange(r);
      diagCopy.textContent = '请按 ⌘C 复制';
    }
  });
});
