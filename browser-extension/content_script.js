// LocalPass Content Script
// 原生表单注入、悬浮菜单与 WebAuthn 拦截

const domain = window.location.hostname;

// 登录表单嵌在 iframe 里的站点（不少路由器 / 企业后台就是这样）：
// 密码框在子框架里，顶层根本查不到。子框架里不做任何 UI，只把抓到的东西转给顶层。
// 顶层框架的 UI 在下面 else 分支里，行为不变。
if (window.top !== window.self) {
  const lpCollectFrameCred = () => {
    let pw = null;
    for (const el of document.querySelectorAll('input')) {
      if (((el.type || '').toLowerCase() === 'password') && el.value) pw = el;
    }
    if (!pw) return null;
    let username = '';
    for (const el of document.querySelectorAll('input')) {
      const t = (el.type || 'text').toLowerCase();
      if (t !== 'text' && t !== 'email' && t !== 'tel') continue;
      if (!el.value || !el.value.trim()) continue;
      if (el.compareDocumentPosition(pw) & Node.DOCUMENT_POSITION_FOLLOWING) username = el.value.trim();
    }
    return { username, password: pw.value, url: location.href, title: document.title };
  };

  let lpRelayed = false;
  const lpRelayFrameCred = () => {
    if (lpRelayed) return;              // submit 与 pagehide 会连着触发，别转两次
    const cred = lpCollectFrameCred();
    if (!cred) return;
    lpRelayed = true;
    try {
      chrome.runtime.sendMessage({ type: "FRAME_CRED", cred });
    } catch (e) { /* 扩展重载时上下文会失效 */ }
  };

  document.addEventListener("submit", lpRelayFrameCred, true);
  window.addEventListener("pagehide", lpRelayFrameCred, true);
  // 弹窗里点「保存当前页面账号」时，后台会向所有 frame 要一次
  chrome.runtime.onMessage.addListener((msg, sender, respond) => {
    if (msg && msg.type === "COLLECT_FRAME_CRED") {
      respond(lpCollectFrameCred());
      return true;
    }
  });
} else {

let activeInput = null;
let shadowContainer = null;
let credentialsCache = null;
let extensionEnabled = true;

// ================= UI Helpers =================
function createShadowHost() {
  const host = document.createElement('div');
  host.style.position = 'fixed';
  host.style.top = '20px';
  host.style.right = '20px';
  host.style.zIndex = '2147483647';
  // 挂到 <html> 而不是 <body>：部分内网后台登录成功后会整块重写 body，
  // 挂在 body 上的提示节点会跟着被清掉。
  (document.documentElement || document.body).appendChild(host);
  return host;
}

let toastHost = null;
function getToastHost() {
  if (!toastHost) {
    toastHost = createShadowHost();
    const root = toastHost.attachShadow({ mode: 'open' });
    // 入场动画只用 transform/scale：opacity 恒为 1。
    // 之前靠 requestAnimationFrame 把 opacity 从 0 改到 1，而后台标签页会暂停 rAF，
    // 结果提示框永远停在 opacity:0——用户什么都看不到，只在日志里留下一次 Fetch。
    const st = document.createElement('style');
    st.textContent = `
      @keyframes lp-slide { from { transform: translateX(10px); } to { transform: translateX(0); } }
      @keyframes lp-pop { from { transform: scale(.96); } to { transform: scale(1); } }
    `;
    root.appendChild(st);
  }
  return toastHost;
}

function showToast(message, duration = 3000) {
  const host = getToastHost();
  const root = host.shadowRoot;
  const toast = document.createElement('div');
  toast.style.cssText = `
    background: #10b981;
    color: white;
    padding: 12px 20px;
    border-radius: 8px;
    margin-bottom: 10px;
    font-family: system-ui, sans-serif;
    font-size: 14px;
    box-shadow: 0 4px 12px rgba(0,0,0,0.15);
    animation: lp-slide .18s ease-out;
  `;
  toast.innerText = message;
  root.appendChild(toast);

  if (duration > 0) {
    setTimeout(() => {
      toast.style.transition = 'opacity .25s ease';
      toast.style.opacity = '0';
      setTimeout(() => toast.remove(), 260);
    }, duration);
  }
}

// 确认弹窗正文只允许极少数排版标签，其余一律按纯文本转义。
// 页面主世界可通过 postMessage 影响部分弹窗文案，不能把任意 HTML 放进 Shadow DOM。
function safeDialogDesc(desc) {
  return String(desc == null ? '' : desc)
    .split(/(<br\s*\/?>|<b>|<\/b>)/gi)
    .map((part) => {
      const t = part.toLowerCase();
      if (t === '<br>' || t === '<br/>' || t === '<br />' || t === '<b>' || t === '</b>') return part;
      return escapeHtml(part);
    })
    .join('');
}

function showConfirmDialog(title, desc, onAllow, onDeny, opts = {}) {
  // 同一个弹窗被通行密钥流程复用（创建/使用 Passkey），按钮文案必须跟着场景走。
  // 之前写死「不保存 / 保存」，点在 Passkey 确认框上就像要保存密码，语义完全错位。
  const confirmLabel = opts.confirmLabel || "保存";
  const cancelLabel = opts.cancelLabel || "不保存";
  const host = getToastHost();
  const root = host.shadowRoot;
  const dialog = document.createElement('div');
  // 标准模态外观：标题栏 + 右上角关闭 × + 独立正文区 + 底部按钮区。
  // 位置仍贴右侧、不加遮罩，所以「像个正经弹窗」和「不挡页面」两个要求同时满足。
  dialog.style.cssText = `
    background: #1e1e24;
    border: 1px solid rgba(255, 255, 255, 0.12);
    color: white;
    padding: 0;
    border-radius: 14px;
    font-family: system-ui, sans-serif;
    width: 340px;
    max-width: calc(100vw - 32px);
    overflow: hidden;
    box-shadow: 0 24px 60px rgba(0,0,0,0.45), 0 2px 8px rgba(0,0,0,0.3);
    pointer-events: auto;
    animation: lp-pop .18s ease-out;
  `;

  dialog.innerHTML = `
    <div style="display:flex;align-items:center;justify-content:space-between;gap:10px;padding:13px 16px;background:rgba(255,255,255,0.03);border-bottom:1px solid rgba(255,255,255,0.08);">
      <div style="font-weight:600;font-size:14px;color:#e2e8f0;">🛡️ ${escapeHtml(title)}</div>
      <span id="lp-countdown" style="margin-left:auto;margin-right:6px;font-size:11px;color:#94a3b8;font-variant-numeric:tabular-nums;"></span>
      <button id="lp-x" title="稍后再说" aria-label="关闭" style="width:24px;height:24px;line-height:1;display:flex;align-items:center;justify-content:center;border:none;border-radius:6px;background:transparent;color:#94a3b8;font-size:16px;cursor:pointer;">×</button>
    </div>
    <div style="font-size:13px;color:#cbd5e1;line-height:1.6;padding:16px;">${safeDialogDesc(desc)}</div>
    <div style="display:flex;gap:10px;justify-content:flex-end;padding:12px 16px;border-top:1px solid rgba(255,255,255,0.08);background:rgba(0,0,0,0.12);">
      <button id="lp-deny" style="padding:8px 14px;border-radius:8px;border:none;background:rgba(255,255,255,0.1);color:white;cursor:pointer;font-size:13px;">${escapeHtml(cancelLabel)}</button>
      <button id="lp-allow" style="padding:8px 18px;border-radius:8px;border:none;background:#10b981;color:white;cursor:pointer;font-weight:600;font-size:13px;">${escapeHtml(confirmLabel)}</button>
    </div>
  `;

  // 默认停在右上角，并且「依次弹出」：
  // 提示层宿主本身是 position:fixed;top:20px;right:20px，这里不再自己定位，
  // 而是作为它的普通子元素参与竖向排列 —— 多个确认框会一个接一个往下排，
  // 与 toast 也共用同一条右栏，不会互相盖住。整条右栏 pointer-events:none，
  // 只有卡片本身接收点击，页面其它地方照常可用。
  const wrap = document.createElement('div');
  wrap.style.cssText = [
    'display:flex',
    'flex-direction:column',
    'align-items:flex-end',
    'gap:10px',
    'pointer-events:none',
    'background:transparent',
    'margin-bottom:10px',
  ].join(';');
  wrap.appendChild(dialog);

  // 超时只收起 UI，不替用户做决定：pending 保留，页面再次可见或下次登录还能再问
  // 倒计时自动消失：右上角显示剩余秒数，数到 0 收起卡片。
  // 保存流程超时 = 「稍后再说」（暂存保留、角标继续亮），通行密钥流程超时 = 取消并回传。
  const countdownEl = dialog.querySelector('#lp-countdown');
  let timer = null;
  if (opts.timeoutMs > 0 && countdownEl) {
    let left = Math.ceil(opts.timeoutMs / 1000);
    countdownEl.textContent = left + 's';
    timer = setInterval(() => {
      left -= 1;
      if (left > 0) {
        countdownEl.textContent = left + 's';
        return;
      }
      if (timer) { clearInterval(timer); timer = null; }
      close();
      if (opts.onTimeout) opts.onTimeout();
      else if (opts.onDismiss) opts.onDismiss();
    }, 1000);
  }
  const stopTimer = () => { if (timer) { clearInterval(timer); timer = null; } };

  dialog.querySelector('#lp-allow').onclick = () => { stopTimer(); close(); onAllow(); };
  dialog.querySelector('#lp-deny').onclick = () => { stopTimer(); close(); onDeny(); };
  // × 和 Esc 只是「稍后再说」：不清理暂存、不标记已处理，角标继续亮着
  // × / Esc：保存流程里是「稍后再说」（暂存留着），通行密钥流程里必须真的取消，
  // 否则 WebAuthn 请求会一直悬着，页面那边只能干等超时。
  const dismiss = () => { stopTimer(); close(); if (opts.onDismiss) opts.onDismiss(); };
  dialog.querySelector('#lp-x').onclick = dismiss;
  const onKey = (ev) => { if (ev.key === 'Escape') { dismiss(); } };
  document.addEventListener('keydown', onKey, true);

  root.appendChild(wrap);
  // 兜底：宿主若被站点样式压成 0 尺寸（transform/zoom），改成自己定位到右上角。
  try {
    if (wrap.getBoundingClientRect().width < 10) {
      wrap.style.cssText = 'position:fixed;right:16px;top:20px;display:flex;flex-direction:column;align-items:flex-end;gap:10px;pointer-events:none;background:transparent;z-index:2147483646;';
      (document.documentElement || document.body).appendChild(wrap);
    }
  } catch (e) { /* 量不到就保持原样 */ }

  function close() {
    stopTimer();
    if (countdownEl) countdownEl.textContent = '';
    document.removeEventListener('keydown', onKey, true);
    wrap.style.transition = 'opacity .2s ease';
    wrap.style.opacity = '0';
    setTimeout(() => wrap.remove(), 220);
  }
}

function showPasskeySelector(passkeys, onSelect, onCancel) {
  const host = getToastHost();
  const root = host.shadowRoot;
  const dialog = document.createElement('div');
  dialog.style.cssText = `
    background: #1e1e24;
    border: 1px solid rgba(255, 255, 255, 0.1);
    color: white;
    padding: 0;
    border-radius: 12px;
    margin-bottom: 10px;
    font-family: system-ui, sans-serif;
    width: 320px;
    box-shadow: 0 18px 45px rgba(0,0,0,0.35);
    pointer-events: auto;
    margin-bottom: 10px;
    animation: lp-pop .18s ease-out;
    overflow: hidden;
  `;
  
  let listHtml = passkeys.map((p, i) => `
    <div class="lp-pk-item" data-idx="${i}" style="padding: 12px 16px; cursor: pointer; border-bottom: 1px solid rgba(255,255,255,0.05); transition: background 0.2s;">
      <div style="font-size: 14px; font-weight: 500;">${escapeHtml(p.username) || '无账号名'}</div>
      <div style="font-size: 12px; color: #10b981; margin-top: 2px;">Passkey</div>
    </div>
  `).join('');
  
  dialog.innerHTML = `
    <div style="padding: 12px 16px; background: rgba(0,0,0,0.2); font-weight: 600; font-size: 14px; color: #10b981; border-bottom: 1px solid rgba(255,255,255,0.05);">
      🛡️ 请选择通行密钥 (Passkey)
    </div>
    <div id="lp-pk-list" style="max-height: 200px; overflow-y: auto;">
      ${listHtml}
    </div>
    <div style="padding: 12px 16px; display: flex; justify-content: flex-end; background: rgba(0,0,0,0.2);">
      <button id="lp-cancel" style="padding: 6px 12px; border-radius: 6px; border: none; background: rgba(255,255,255,0.1); color: white; cursor: pointer;">取消</button>
    </div>
  `;
  
  dialog.querySelector('#lp-cancel').onclick = () => { close(); onCancel(); };
  const items = dialog.querySelectorAll('.lp-pk-item');
  items.forEach(item => {
    item.onmouseover = () => item.style.background = 'rgba(255,255,255,0.1)';
    item.onmouseout = () => item.style.background = 'transparent';
    item.onclick = () => {
      const idx = item.getAttribute('data-idx');
      close();
      onSelect(passkeys[idx]);
    };
  });
  
  root.appendChild(dialog);

  // 入场只用 CSS 动画：早期这里靠 requestAnimationFrame 改 opacity，
  // 而后台标签页会暂停 rAF —— 选择框永远停在 opacity:0，用户什么都看不到。
  function close() {
    dialog.style.transition = 'opacity .2s ease';
    dialog.style.opacity = '0';
    setTimeout(() => dialog.remove(), 220);
  }
}

// ================= WebAuthn Intercept =================
const script = document.createElement('script');
script.src = chrome.runtime.getURL('webauthn_inject.js');
script.onload = function() { this.remove(); };
(document.head || document.documentElement).appendChild(script);

// 页面主世界伪造的 postMessage 不得借扩展特权读写密码库或 WebAuthn 凭据。
// WebAuthn 规范中 rpId 必须是当前页面主机名或其父域，origin 也须与当前页面一致。
function isValidWebAuthnPayload(payload) {
  if (!payload || typeof payload !== 'object') return false;
  if (typeof payload.rpId !== 'string' || !payload.rpId) return false;
  const host = window.location.hostname.toLowerCase();
  const rp = payload.rpId.toLowerCase();
  if (host !== rp && !host.endsWith('.' + rp)) return false;
  if (payload.origin !== undefined && payload.origin !== window.location.origin) return false;
  return true;
}

window.addEventListener("message", (event) => {
  if (event.source !== window || event.origin !== window.location.origin || !event.data || !event.data.type) return;
  if (event.data.type !== "LP_WEBAUTHN_CREATE_REQ" && event.data.type !== "LP_WEBAUTHN_GET_REQ") return;
  if (!isValidWebAuthnPayload(event.data.payload)) return;

  // 扩展被关闭时，Passkey 请求一律回退给系统处理
  if (!extensionEnabled) {
    if (event.data.type === "LP_WEBAUTHN_CREATE_REQ") {
      window.postMessage({ type: "LP_WEBAUTHN_CREATE_RES", reqId: event.data.reqId, error: "Fallback" }, "*");
    } else if (event.data.type === "LP_WEBAUTHN_GET_REQ") {
      window.postMessage({ type: "LP_WEBAUTHN_GET_RES", reqId: event.data.reqId, error: "Fallback" }, "*");
    }
    return;
  }

  if (event.data.type === "LP_WEBAUTHN_CREATE_REQ") {
    showConfirmDialog(
      "创建通行密钥 (Passkey)",
      `网站 ${event.data.payload.rpId} 请求为您创建 Passkey。<br/>账号: ${event.data.payload.userName}`,
      () => {
        chrome.runtime.sendMessage({ type: "WEBAUTHN_CREATE", payload: event.data.payload }, (response) => {
          let errMsg = response.success ? null : (response.error || "Failed to create passkey");
          if (errMsg && (errMsg.includes("Failed to fetch") || errMsg.includes("vault is locked"))) {
            errMsg = "Fallback";
            alert("LocalPass 桌面端似乎未启动或已被锁定。通行密钥请求将转交系统处理。");
          }
          window.postMessage({
            type: "LP_WEBAUTHN_CREATE_RES",
            reqId: event.data.reqId,
            data: response.success ? response.data : null,
            error: errMsg
          }, "*");
        });
      },
      () => {
        window.postMessage({ type: "LP_WEBAUTHN_CREATE_RES", reqId: event.data.reqId, error: "User cancelled" }, "*");
      },
      {
        confirmLabel: "创建",
        cancelLabel: "取消",
        timeoutMs: 10000,
        onDismiss: () => window.postMessage({ type: "LP_WEBAUTHN_CREATE_RES", reqId: event.data.reqId, error: "User cancelled" }, "*"),
      }
    );
  }

  if (event.data.type === "LP_WEBAUTHN_GET_REQ") {
    // 1. Fetch passkeys for this domain
    chrome.runtime.sendMessage({ type: "FETCH_PASSWORDS", domain: event.data.payload.rpId }, (res) => {
      if (res && res.success && res.data) {
        const passkeys = res.data.filter(c => c.type === 'passkey');
        
        if (passkeys.length === 0) {
          // fallback asking if they want to proceed (maybe hardware key?)
          showConfirmDialog("使用通行密钥登录", `LocalPass 未找到该网站的 Passkey。是否转交系统处理？`,
            () => executeWebAuthnGet(event, null, false),
            () => window.postMessage({ type: "LP_WEBAUTHN_GET_RES", reqId: event.data.reqId, error: "User cancelled" }, "*"),
            {
              confirmLabel: "转交系统",
              cancelLabel: "取消",
              timeoutMs: 10000,
              onDismiss: () => window.postMessage({ type: "LP_WEBAUTHN_GET_RES", reqId: event.data.reqId, error: "User cancelled" }, "*"),
            }
          );
        } else if (passkeys.length === 1) {
          showConfirmDialog("使用通行密钥登录", `以 ${passkeys[0].username} 身份登录 ${event.data.payload.rpId}？`,
            () => executeWebAuthnGet(event, passkeys[0]),
            () => window.postMessage({ type: "LP_WEBAUTHN_GET_RES", reqId: event.data.reqId, error: "User cancelled" }, "*"),
            {
              confirmLabel: "使用此密钥",
              cancelLabel: "取消",
              timeoutMs: 10000,
              onDismiss: () => window.postMessage({ type: "LP_WEBAUTHN_GET_RES", reqId: event.data.reqId, error: "User cancelled" }, "*"),
            }
          );
        } else {
          showPasskeySelector(passkeys, 
            (selected) => executeWebAuthnGet(event, selected),
            () => window.postMessage({ type: "LP_WEBAUTHN_GET_RES", reqId: event.data.reqId, error: "User cancelled" }, "*")
          );
        }
      } else {
        // failed to fetch, fallback
        executeWebAuthnGet(event, null);
      }
    });
  }
});

function executeWebAuthnGet(event, selectedPasskey, needsVerify = true) {
  const payload = event.data.payload;
  if (selectedPasskey && selectedPasskey.passkey && selectedPasskey.passkey.credentialId) {
    payload.credentialId = selectedPasskey.passkey.credentialId;
  }

  const sendGet = () => {
    chrome.runtime.sendMessage({ type: "WEBAUTHN_GET", payload: payload }, (response) => {
      let errMsg = response.success ? null : (response.error || "Failed to authenticate passkey");
      if (errMsg && (errMsg.includes("Failed to fetch") || errMsg.includes("vault is locked"))) {
        errMsg = "Fallback";
        alert("LocalPass 桌面端似乎未启动或已被锁定。验证请求将转交系统处理。");
      }
      window.postMessage({
        type: "LP_WEBAUTHN_GET_RES",
        reqId: event.data.reqId,
        data: response.success ? response.data : null,
        error: errMsg
      }, "*");
    });
  };

  // 使用已有 Passkey 签名属于敏感操作，先做系统指纹/主密码二次验证（服务端强制校验凭证）
  if (!needsVerify) {
    sendGet();
    return;
  }
  showToast("⌛ 等待系统指纹/密码验证...", -1);
  chrome.runtime.sendMessage({ type: "VERIFY_AUTH" }, (res) => {
    const h = getToastHost();
    if (h && h.shadowRoot) h.shadowRoot.innerHTML = '';
    if (!res || !res.success) {
      window.postMessage({ type: "LP_WEBAUTHN_GET_RES", reqId: event.data.reqId, error: "User cancelled" }, "*");
      return;
    }
    sendGet();
  });
}

// ================= Autofill =================
function initAutofill() {
  document.addEventListener('focusin', handleFocus);
  document.addEventListener('click', handleClickOutside);
}

/* ---------- 登录字段识别（填充与保存共用同一套判断） ---------- */

function isPasswordField(el) {
  return !!el && el.tagName === 'INPUT' && (el.type || '').toLowerCase() === 'password';
}

// 账号框：文本 / 邮箱 / 手机号。type 读 IDL 属性，没写 type 的 input 已经是 "text"。
function isTextField(el) {
  if (!el || el.tagName !== 'INPUT') return false;
  const t = (el.type || 'text').toLowerCase();
  return t === 'text' || t === 'email' || t === 'tel';
}

// 一眼能认出是登录账号框：autocomplete 明确声明，或 name/id/placeholder 带账号字样。
function looksLikeUsernameField(el) {
  const ac = (el.autocomplete || '').toLowerCase();
  if (ac === 'username' || ac === 'email' || ac.indexOf('tel') === 0) return true;
  const hint = [el.name, el.id, el.placeholder, el.getAttribute('aria-label'), el.className]
    .join(' ').toLowerCase();
  return /user|account|login|email|mail|phone|mobile|账号|账户|用户|邮箱|手机|登录/.test(hint);
}

// 容器里的全部密码框。
//
// 与账号框、保存侧统一按 IDL 属性逐个判断，不再混用属性选择器：
// 账号框那一侧就是被 input[type="text"] 选择器坑过——没写 type 的 <input name="username">
// 匹配不上，密码填了、账号却是空的。
function passwordFields(scope) {
  if (!scope || !scope.querySelectorAll) return [];
  return Array.from(scope.querySelectorAll('input')).filter(isPasswordField);
}

// scopeWithPassword 找到能与 field 配对使用的那块登录区域。
//
// 以前只认「field 所在的 <form> 里有密码框」，没有 <form> 的登录框（前端框架拼接的
// 登录页、路由器后台）、手机号输入框（type="tel"）点上去都不会提示，账号就填不进去。
//
// 顺序：<form> → 逐级向上的共同父容器（最多 8 层）→ 整页。整页一级有风险：
// 页面上任何文本框都可能弹出密码菜单，所以只对 looksLikeUsernameField 认可的账号框开放。
// 分步登录（先账号后密码）的页面上没有密码框，同样按整页处理，只填账号。
function scopeWithPassword(field) {
  if (!field || !field.closest) return null;
  const form = field.closest('form');
  if (form && passwordFields(form).length > 0) return form;
  let node = field.parentElement;
  for (let i = 0; i < 8 && node && node !== document.body; i++) {
    if (passwordFields(node).length > 0) return node;
    node = node.parentElement;
  }
  return looksLikeUsernameField(field) ? document : null;
}

// 从密码框往前找账号框：候选是同一容器里、排在密码框之前、可编辑的文本类输入框。
// 优先取带账号字样的最后一个；一个都不像账号时返回 null，交给调用方沿用旧规则。
function usernameFieldBefore(passwordEl, scope) {
  const candidates = Array.from(scope.querySelectorAll('input')).filter((el) => {
    if (!isTextField(el) || el.disabled || el.readOnly) return false;
    return el.compareDocumentPosition(passwordEl) & Node.DOCUMENT_POSITION_FOLLOWING;
  });
  const named = candidates.filter(looksLikeUsernameField);
  return named.length ? named[named.length - 1] : null;
}

function handleFocus(e) {
  const target = e.target;

  if (isPasswordField(target)) {
    activeInput = target;
    fetchAndShowMenu(target);
    return;
  }

  // 账号框 / 邮箱框 / 手机号框：只要能找到和它配对的登录区域就提示，
  // 选中的账号会填进当前这个框，而不是容器里的第一个文本框。
  if (isTextField(target)) {
    if (!scopeWithPassword(target)) return;
    activeInput = target;
    fetchAndShowMenu(target);
  }
}

function fetchAndShowMenu(inputEl) {
  if (credentialsCache) {
    if (credentialsCache.length > 0) showMenu(inputEl, credentialsCache.filter(c => c.type === 'password'));
    return;
  }

  chrome.runtime.sendMessage({ type: "FETCH_PASSWORDS", domain: domain }, (response) => {
    // 只在有结果时写缓存：桌面端当时锁着/没起来的话，下次聚焦还能重试
    if (response && response.success && response.data && response.data.length > 0) {
      credentialsCache = response.data;
      showMenu(inputEl, credentialsCache.filter(c => c.type === 'password'));
    }
  });
}

function showMenu(inputEl, credentials) {
  removeMenu();
  if (credentials.length === 0) return;
  
  const rect = inputEl.getBoundingClientRect();
  
  shadowContainer = document.createElement('div');
  shadowContainer.style.position = 'absolute';
  shadowContainer.style.top = `${window.scrollY + rect.bottom + 5}px`;
  shadowContainer.style.left = `${window.scrollX + rect.left}px`;
  shadowContainer.style.zIndex = '2147483647';
  // 容器本身不吃指针事件：菜单下方的「登录」按钮点得着。
  // 之前整块 250px 宽的菜单压住按钮，用户第一下点击被菜单吃掉，按钮毫无反应。
  shadowContainer.style.pointerEvents = 'none';
  
  const shadowRoot = shadowContainer.attachShadow({ mode: 'closed' });
  
  const style = document.createElement('style');
  style.textContent = `
    .lp-menu { background: #1e1e24; border: 1px solid rgba(255, 255, 255, 0.1); border-radius: 8px; box-shadow: 0 10px 25px rgba(0,0,0,0.5); font-family: system-ui, sans-serif; width: 250px; overflow: hidden; color: #fff; pointer-events: none; max-height: 240px; overflow-y: auto; }
    .lp-header { padding: 8px 12px; font-size: 12px; color: #9ca3af; background: rgba(0,0,0,0.2); border-bottom: 1px solid rgba(255,255,255,0.05); }
    .lp-item { padding: 10px 12px; cursor: pointer; transition: background 0.15s; pointer-events: auto; }
    .lp-item:hover { background: rgba(255,255,255,0.1); }
    .lp-title { font-size: 14px; font-weight: 500; margin-bottom: 2px; }
    .lp-username { font-size: 12px; color: #9ca3af; }
  `;
  shadowRoot.appendChild(style);
  
  const menu = document.createElement('div');
  menu.className = 'lp-menu';
  
  const header = document.createElement('div');
  header.className = 'lp-header';
  header.textContent = `🛡️ 发现 ${credentials.length} 个账号`;
  menu.appendChild(header);
  
  credentials.forEach(cred => {
    const item = document.createElement('div');
    item.className = 'lp-item';
    item.innerHTML = `
      <div class="lp-title">${escapeHtml(cred.title) || escapeHtml(domain)}</div>
      <div class="lp-username">${escapeHtml(cred.username) || '无账号名'}</div>
    `;
    item.addEventListener('mousedown', (e) => {
      e.preventDefault();
      e.stopPropagation();
      removeMenu();
      
      // Verification Step
      showToast("⌛ 等待系统指纹/密码验证...", -1); // 永久，直到验证结束
      chrome.runtime.sendMessage({ type: "VERIFY_AUTH" }, (res) => {
        // 移除永久 Toast
        const h = getToastHost();
        h.shadowRoot.innerHTML = '';
        
        if (res && res.success) {
          fillCredentials(cred);
          showToast("✅ 验证通过，已填充", 2000);
        } else {
          showToast("❌ 验证失败", 3000);
        }
      });
    });
    menu.appendChild(item);
  });
  
  shadowRoot.appendChild(menu);
  document.body.appendChild(shadowContainer);

  // 下方空间不够就翻到输入框上方，别把菜单顶到屏幕外
  try {
    const mh = menu.getBoundingClientRect().height;
    if (mh > 0 && rect.bottom + mh + 16 > window.innerHeight && rect.top - mh - 8 > 0) {
      shadowContainer.style.top = `${window.scrollY + rect.top - mh - 8}px`;
    }
  } catch (e) { /* 量不到就不翻，保持原位 */ }
}

function fillCredentials(cred) {
  const trigger = activeInput;
  if (!trigger || !document.contains(trigger)) return;

  // 从账号框触发：填的就是用户点的这个框，登录区域按它来定。
  // 从密码框触发：登录区域与保存侧共用 resolveScope。
  let userInp = null, passInp = null;
  if (isTextField(trigger)) userInp = trigger;
  if (isPasswordField(trigger)) passInp = trigger;
  const scope = isPasswordField(trigger) ? resolveScope(trigger) : (scopeWithPassword(trigger) || document);

  if (!passInp) passInp = passwordFields(scope)[0] || null;
  if (!userInp && passInp) {
    // 优先取密码框前面最像账号的那个（表单里账号框之前常有别的输入框，
    // 直接取「第一个文本框」会填错地方）；认不出再退回第一个文本框。
    userInp = usernameFieldBefore(passInp, scope) ||
      Array.from(scope.querySelectorAll('input')).filter(isTextField)[0] || null;
  }

  if (userInp && cred.username) {
    userInp.value = cred.username;
    markFilled(userInp);
    dispatchEvents(userInp);
  }
  if (passInp && cred.password) {
    passInp.value = cred.password;
    markFilled(passInp);
    dispatchEvents(passInp);
  }
  if (!userInp && !passInp) return;
  // 是扩展填的，本次登录不应再提示「保存密码」
  lastCapture = { hash: credHash({ username: cred.username, password: cred.password }), at: Date.now() };
  clearPending();
}

// 标记字段为「扩展填充」，用户自己改动时在 onFieldUserEdit 里清掉
function markFilled(el) {
  try {
    el.dataset.lpFilled = '1';
    el.style.boxShadow = '0 0 0 2px #3b82f6 inset';
  } catch (e) { /* ignore */ }
}

function dispatchEvents(element) {
  element.dispatchEvent(new Event('input', { bubbles: true }));
  element.dispatchEvent(new Event('change', { bubbles: true }));
}

function removeMenu() {
  if (shadowContainer && shadowContainer.parentNode) shadowContainer.parentNode.removeChild(shadowContainer);
  shadowContainer = null;
}

function handleClickOutside(e) {
  if (shadowContainer && e.target !== activeInput) removeMenu();
}

// ================= 启用/停用控制 =================
function startExtension() {
  initAutofill();
  // 保存捕获：四路触发 + 离场兜底，见下方「保存密码」
  document.addEventListener("submit", onSaveSubmitCapture, true);
  document.addEventListener("click", onSaveClickCapture, true);
  document.addEventListener("keydown", onSaveKeyCapture, true);
  document.addEventListener("change", onSaveChangeCapture, true);
  document.addEventListener("input", onFieldUserEdit, true);
  window.addEventListener("pagehide", flushPendingSave, true);
  // 从后台标签切回来：之前因为不可见而压住的保存提示，这时候补弹
  document.addEventListener("visibilitychange", () => {
    if (document.visibilityState !== "visible") return;
    if (promptTimer) return;                      // 已有待执行的提示
    if (Date.now() - lastOfferAt < 3000) return;  // 刚弹过，防抖
    const pending = peekPending();
    if (!pending || isHandled(credHash(pending))) return;
    if (pending.offeredAt && Date.now() - pending.offeredAt < 30000) return; // 30 秒内刚提示过
    setTimeout(() => offerSave(pending), 300);
  });
  window.addEventListener("beforeunload", flushPendingSave, true);
  // 升级/重开后，之前留下的暂存也要点亮角标，否则用户不知道还有账号没存
  if (peekPending()) notifyPending(true);
  schedulePendingResume();
}

function stopExtension() {
  document.removeEventListener("focusin", handleFocus);
  document.removeEventListener("click", handleClickOutside);
  document.removeEventListener("submit", onSaveSubmitCapture, true);
  document.removeEventListener("click", onSaveClickCapture, true);
  document.removeEventListener("keydown", onSaveKeyCapture, true);
  document.removeEventListener("change", onSaveChangeCapture, true);
  document.removeEventListener("input", onFieldUserEdit, true);
  window.removeEventListener("pagehide", flushPendingSave, true);
  window.removeEventListener("beforeunload", flushPendingSave, true);
  removeMenu();
  credentialsCache = null;
}

// ================= 保存密码 =================
//
// 为什么这么做：坚果云这类站点是「服务端 POST 表单」——点登录后页面立刻跳转，
// 旧实现在 submit 里先异步问桌面端要列表、再弹确认框，等结果回来页面已经在卸载，
// 弹窗自然永远看不到（注册页多步流程更糟）。所以改成：
//
//   1. 立即抓取账号/密码，同步写进 sessionStorage（同源跳转后仍存活）；
//   2. 页面没跳走（AJAX 登录）→ 600ms 后原地弹确认；
//   3. 页面跳走了 → 目标页加载时读取暂存并弹确认；
//   4. 桌面端未解锁/未连接时明确提示，并把暂存留住，下次进入该站点再试。

const PENDING_KEY = "lp_pending_save_v1";
const HANDLED_KEY = "lp_handled_saves_v1";
const PENDING_TTL = 10 * 60 * 1000;   // 暂存有效期 10 分钟
const RE_OFFER_GAP = 2 * 60 * 1000;   // 同一份暂存至少间隔 2 分钟才重复弹

let promptTimer = null;
let lastOfferAt = 0;   // 上次真正弹出保存提示的时间
let lastOfferHash = ""; // 上次提示过的凭据指纹，用于挡住同一份凭据的重复提示
let lastOfferedHash = ""; // 最近一次真正弹出确认框的凭据指纹
let lastOfferedAt = 0;
let navigateGuard = false;
let lastCapture = null;               // { hash, at }

function getHost(rawUrl) {
  if (!rawUrl) return "";
  try {
    const u = new URL(rawUrl.indexOf("://") === -1 ? "https://" + rawUrl : rawUrl);
    return u.hostname;
  } catch (e) {
    return "";
  }
}

function escapeHtml(str) {
  return (str || "").replace(/[&<>"']/g, c => ({
    "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;"
  }[c]));
}

/* ---------- 凭据抓取 ---------- */

function isVisible(el) {
  if (!el) return false;
  const rect = el.getBoundingClientRect();
  if (rect.width === 0 && rect.height === 0) return false;
  const st = window.getComputedStyle(el);
  return st.visibility !== "hidden" && st.display !== "none";
}

function isFilledByUs(el) {
  return el.dataset.lpFilled === "1" || (el.style.boxShadow || "").includes("#3b82f6");
}

// 账号框判定：密码框之前最近的、有值的可见文本输入
function guessUsername(passwordEl, scope) {
  let best = null;
  // 用 IDL 属性 el.type：没写 type 的 input 取到的已经是 "text"。
  // 之前用属性选择器 input[type="text"]，把 <input name="username"> 这类默认文本框整个漏掉，
  // 结果路由器那类页面存进去的条目「账号: 无账号名」——也正是本次报障页面的写法。
  const all = scope.querySelectorAll("input");
  for (const el of all) {
    const t = (el.type || "text").toLowerCase();
    if (t !== "text" && t !== "email" && t !== "tel") continue;
    if (el.disabled || el.readOnly) continue;
    if (!el.value || !el.value.trim()) continue;
    if (!isVisible(el)) continue;
    // passwordEl 出现在 el 之后 → el 在密码框前面
    if (el.compareDocumentPosition(passwordEl) & Node.DOCUMENT_POSITION_FOLLOWING) best = el;
  }
  return best ? best.value.trim() : "";
}

// 找到包含密码框的容器：优先 form，其次最近的祖先，最后整页
function resolveScope(startEl) {
  if (startEl && startEl.closest) {
    const form = startEl.closest("form");
    if (form) return form;
    let node = startEl;
    for (let i = 0; i < 8 && node && node !== document.body; i++) {
      if (node.querySelector && passwordFields(node).length > 0) return node;
      node = node.parentElement;
    }
  }
  return document;
}

function collectCredential(sourceEl) {
  const scope = resolveScope(sourceEl);
  const passwords = passwordFields(scope)
    .filter(p => p.value && !isFilledByUs(p));
  if (passwords.length === 0) return null;

  const passEl = passwords[0];
  const username = guessUsername(passEl, scope) || guessUsername(passEl, document);

  return {
    username,
    password: passEl.value,
    url: location.href,
    title: document.title || domain,
    host: location.hostname,
  };
}

function credHash(cred) {
  const s = (cred.username || "") + "\u0000" + (cred.password || "");
  let h = 5381;
  for (let i = 0; i < s.length; i++) h = ((h << 5) + h + s.charCodeAt(i)) >>> 0;
  return h.toString(36);
}

/* ---------- sessionStorage 暂存（跨 POST 跳转存活） ---------- */

function stashPending(cred) {
  try {
    sessionStorage.setItem(PENDING_KEY, JSON.stringify({ ...cred, at: Date.now() }));
  } catch (e) { /* 隐私模式等场景忽略 */ }
}

// 让工具栏图标带上角标：页面里的弹窗会被站点样式/整页重绘干掉，
// 角标是页面之外唯一稳定的提示，用户点开弹窗就能补救。
function notifyPending(has) {
  try {
    chrome.runtime.sendMessage({ type: "PENDING_STATE", has: !!has });
  } catch (e) { /* 上下文失效忽略 */ }
}

function peekPending() {
  try {
    const raw = sessionStorage.getItem(PENDING_KEY);
    if (!raw) return null;
    const p = JSON.parse(raw);
    if (!p || !p.password) return null;
    if (Date.now() - (p.at || 0) > PENDING_TTL) { sessionStorage.removeItem(PENDING_KEY); return null; }
    if (p.host && p.host !== location.hostname) return null;  // 跨站跳转不归这个页面管
    return p;
  } catch (e) {
    return null;
  }
}

function clearPending() {
  try { sessionStorage.removeItem(PENDING_KEY); } catch (e) { /* ignore */ }
  notifyPending(false);
}

function markPendingOffered() {
  try {
    const raw = sessionStorage.getItem(PENDING_KEY);
    if (!raw) return;
    const p = JSON.parse(raw);
    p.offeredAt = Date.now();
    sessionStorage.setItem(PENDING_KEY, JSON.stringify(p));
  } catch (e) { /* ignore */ }
}

/* ---------- 已处理记录（避免同一次登录反复弹） ---------- */

function handledList() {
  try { return JSON.parse(sessionStorage.getItem(HANDLED_KEY) || "[]"); } catch (e) { return []; }
}

function isHandled(hash) {
  return handledList().indexOf(hash) !== -1;
}

function markHandled(hash) {
  try {
    const list = handledList().filter(h => h !== hash);
    list.push(hash);
    sessionStorage.setItem(HANDLED_KEY, JSON.stringify(list.slice(-20)));
  } catch (e) { /* ignore */ }
}

/* ---------- 捕获入口 ---------- */

function captureCredential(sourceEl, opts = {}) {
  if (!extensionEnabled) return;

  const cred = collectCredential(sourceEl);
  if (!cred) return;

  const hash = credHash(cred);
  if (lastCapture && lastCapture.hash === hash && Date.now() - lastCapture.at < 3000) {
    // 同一个凭据刚被抓过一次（多数是 blur 的静默捕获先到），
    // 但这次是非静默触发（点了登录按钮/回车），补一次提示：
    // 否则静默那次会把真正的提交流程吃掉，用户永远看不到确认框。
    if (!opts.silent && !promptTimer) schedulePrompt(cred);
    return;
  }
  lastCapture = { hash, at: Date.now() };

  // 先落盘再弹窗：即使页面马上跳走也不会丢
  stashPending(cred);
  notifyPending(true);

  if (opts.silent) return;
  schedulePrompt(cred);
}

function schedulePrompt(cred) {
  if (promptTimer) clearTimeout(promptTimer);
  promptTimer = setTimeout(() => {
    promptTimer = null;
    if (navigateGuard || document.visibilityState === "hidden") return;  // 已跳走，交给目标页
    offerSave(cred);
  }, 600);
}

function onSaveSubmitCapture(e) {
  const form = e.target;
  if (!form || form.tagName !== "FORM") return;
  captureCredential(form);
}

function onSaveClickCapture(e) {
  if (!extensionEnabled) return;
  const t = e.target;
  if (!t || t.nodeType !== 1) return;

  // 路由器 / 内网后台的「登录」经常不是 <button>，而是 <div class="login-btn">、
  // <img src="login.gif" onclick="...">、<input type="image">。旧选择器只认
  // button/submit/role/a/.btn，这些写法一律漏掉 —— 点登录后既没提示也没入库。
  const btn = t.closest('button, input[type="submit"], input[type="image"], input[type="button"], [role="button"], a, .btn, .button, [class*="btn"], [class*="button"], [class*="login"], [class*="submit"], [id*="login"], [id*="submit"]');
  if (!btn) return;

  const label = (btn.innerText || btn.value || btn.getAttribute("aria-label") || btn.getAttribute("title") || "").trim();
  const isSubmitBtn = btn.type === "submit" || btn.type === "image";
  // 只认「登录/注册/下一步」这类文案或真正的 submit 按钮，避免点「显示密码」也触发
  const looksLikeSubmit = /登录|登陆|注册|创建账号|完成注册|提交|下一步|确定|sign\s?in|log\s?in|sign\s?up|signup|register|submit|continue/i.test(label);
  const classHint = /btn|button|login|submit|signin|logon/i.test(String(btn.className || "")) || /login|submit/i.test(String(btn.id || ""));
  if (!isSubmitBtn && !looksLikeSubmit && !classHint) return;

  // 真表单里的提交按钮：先静默暂存，提示交给 submit 事件。
  // 这样坚果云那种「点登录 → 先弹图形验证码 → 通过才真正提交」的流程不会在验证码阶段就提示，
  // 也避免验证码输错/取消时给一个根本没登录成功的密码弹「保存」。
  const inForm = !!btn.closest('form');
  captureCredential(btn, { silent: inForm && isSubmitBtn });
}

function onSaveKeyCapture(e) {
  if (!extensionEnabled) return;
  if (e.key !== "Enter" || e.isComposing) return;
  const t = e.target;
  if (!t || t.tagName !== "INPUT") return;
  const type = (t.type || "").toLowerCase();
  if (type !== "password" && type !== "text" && type !== "email" && type !== "tel") return;
  captureCredential(t);
}

// 字段失焦/变更时静默记一份，供 pagehide 兜底使用
function onSaveChangeCapture(e) {
  const t = e.target;
  if (!t || t.tagName !== "INPUT" || (t.type || "").toLowerCase() !== "password") return;
  captureCredential(t, { silent: true });
}

// 用户在自动填充过的密码框里自己改过内容 → 视为新凭据，允许保存
function onFieldUserEdit(e) {
  const t = e.target;
  if (!t || t.tagName !== "INPUT") return;
  if (!e.isTrusted) return;
  if (t.dataset.lpFilled === "1") {
    delete t.dataset.lpFilled;
    t.style.boxShadow = "";
  }
}

function flushPendingSave() {
  navigateGuard = true;
  captureCredential(document.activeElement, { silent: true });
}

/* ---------- 提示与落库 ---------- */

function findExistingCred(list, username) {
  const u = (username || "").toLowerCase();
  if (!u) return null;  // 没有账号名时不判重，避免把别人的条目当成本账号
  return (list || []).find(c =>
    c.type === "password" &&
    (c.username || "").toLowerCase() === u &&
    getHost(c.url).toLowerCase() === domain.toLowerCase()
  ) || null;
}

function offerSave(cred) {
  const hash = credHash(cred);
  if (isHandled(hash)) { clearPending(); return; }
  // 同一份凭据 5 秒内只弹一张卡：blur 静默捕获、点击、pagehide 三条路都会走到这里，
  // 不挡的话右栏会叠出两张一模一样的确认框。
  if (hash === lastOfferedHash && Date.now() - lastOfferedAt < 5000) return;
  lastOfferedHash = hash;
  lastOfferedAt = Date.now();

  // 后台标签页弹窗用户看不见，只会留下一次 Fetch 记录。
  // 先留着 pending，等页面可见时由 visibilitychange 重新提示。
  if (document.visibilityState === 'hidden') return;
  lastOfferAt = Date.now();

  try {
    chrome.runtime.sendMessage({ type: "FETCH_PASSWORDS", domain: domain }, (res) => {
      const failed = chrome.runtime.lastError || !res;
      if (failed) {
        // 暂存留着：等桌面端启动/解锁后再次进入该站点还能保存
        showToast("⚠️ LocalPass 桌面端未连接，暂未保存（已暂存 10 分钟）", 4000);
        return;
      }
      if (!res.success) {
        const locked = /locked|未解锁/i.test(res.error || "");
        showToast(locked ? "🔒 LocalPass 已锁定，解锁后再登录一次即可保存" : "⚠️ 无法读取密码库，暂未保存", 4000);
        return;
      }

      const existing = findExistingCred(res.data, cred.username);
      if (existing && existing.password === cred.password) {
        clearPending();
        markHandled(hash);
        showToast("ℹ️ LocalPass: 该账号已保存，跳过", 2500);
        return;
      }

      const isUpdate = !!existing;
      showConfirmDialog(
        isUpdate ? "更新密码" : "保存密码",
        isUpdate
          ? `该账号已存在，是否用本次输入的密码更新？<br/>账号: <b>${cred.username || '无账号名'}</b><br/>站点: <b>${domain}</b>`
          : `LocalPass 是否保存此账号？<br/>账号: <b>${cred.username || '无账号名'}</b><br/>站点: <b>${domain}</b>`,
        () => saveCredential(cred, hash),
        () => {
          clearPending();
          markHandled(hash);  // 用户明确拒绝，本次会话不再打扰
          showToast("已取消保存", 2000);
        },
        {
          // 10 秒倒计时后自动收起（标题栏有剩余秒数，不是静悄悄消失）。
          // 收起 ≠ 放弃：暂存与角标都还在，点开图标仍能补存。
          timeoutMs: 10000,
        }
      );
    });
  } catch (err) {
    // 扩展被更新/重载后旧脚本上下文会失效
    showToast("⚠️ 扩展上下文已失效，请刷新页面", 3000);
  }
}

// 生成条目 ID。
//
// crypto.randomUUID 只在安全上下文（HTTPS / localhost）里存在；内网设备后台这类
// http://192.168.x.x 页面是不安全上下文，内容脚本里 crypto.randomUUID 是 undefined，
// 直接调用抛 TypeError，保存请求根本发不到桌面端。getRandomValues 没有这个限制，
// 缺 randomUUID 时用它按 RFC 4122 拼一个 v4。
function newItemId() {
  if (typeof crypto.randomUUID === "function") return crypto.randomUUID();
  const b = crypto.getRandomValues(new Uint8Array(16));
  b[6] = (b[6] & 0x0f) | 0x40;
  b[8] = (b[8] & 0x3f) | 0x80;
  const h = Array.from(b, (x) => x.toString(16).padStart(2, "0")).join("");
  return `${h.slice(0, 8)}-${h.slice(8, 12)}-${h.slice(12, 16)}-${h.slice(16, 20)}-${h.slice(20)}`;
}

function saveCredential(cred, hash) {
  const payload = {
    id: newItemId(),
    title: cred.title || domain,
    url: cred.url || location.href,
    username: cred.username,
    password: cred.password,
    type: "password",
  };

  try {
    chrome.runtime.sendMessage({ type: "SAVE_PASSWORD", payload }, (saveRes) => {
      const lastErr = chrome.runtime.lastError && chrome.runtime.lastError.message;
      if (saveRes && saveRes.success && !saveRes.offline) {
        clearPending();
        markHandled(hash);
        showToast("✅ LocalPass: 已保存此账号", 3000);
      } else if (saveRes && saveRes.success && saveRes.offline) {
        // 暂存 ≠ 已写入：明确告诉用户还没进库，以及为什么
        clearPending();
        markHandled(hash);
        showToast("🕓 LocalPass: 已暂存（" + (saveRes.reason || "桌面端暂不可用") + "），恢复后自动写入", 4500);
      } else {
        // 保存失败不清暂存，允许稍后重试
        const why = (saveRes && saveRes.error) || lastErr || "未收到桌面端响应";
        showToast("❌ LocalPass: 保存失败（" + why + "）", 6000);
      }
    });
  } catch (err) {
    showToast("⚠️ 扩展上下文已失效，请刷新页面", 3000);
  }
}

/* ---------- 页面加载后续弹（POST 跳转后的那一页） ---------- */

function schedulePendingResume() {
  // 等页面渲染稳定再弹，避免和站点自己的登录跳转动画打架
  setTimeout(() => {
    if (!extensionEnabled) return;
    const pending = peekPending();
    if (!pending) return;
    // 每次页面加载都允许提示一次：内网后台点登录后整页重载，
    // 若上一次提示被站点重绘吃掉，靠 offeredAt 压制就永远等不到下一次。
    if (pending.offeredAt && Date.now() - pending.offeredAt < 5000) return;
    if (isHandled(credHash(pending))) { clearPending(); return; }
    markPendingOffered();
    offerSave(pending);
  }, 900);
}

// ================= 启动 =================
chrome.storage.local.get("lp_enabled", (r) => {
  if (r.lp_enabled === false) {
    extensionEnabled = false;
    stopExtension();
  }
});

chrome.storage.onChanged.addListener((changes, area) => {
  if (area !== "local" || !changes.lp_enabled) return;
  const on = changes.lp_enabled.newValue !== false;
  if (on === extensionEnabled) return;
  extensionEnabled = on;
  if (on) startExtension();
  else stopExtension();
});

startExtension();

// 诊断：弹窗里点「诊断当前页面」时回报本页的捕获状态。
// 之前只能靠猜「到底有没有注入、有没有抓到、是不是被别的副本抢了」，一句话就能问清。
chrome.runtime.onMessage.addListener((msg, sender, respond) => {
  if (!msg || msg.type !== "LP_DIAG") return;
  const pw = passwordFields(document);
  const first = pw[0];
  const scope = first ? resolveScope(first) : document;
  respond({
    injected: true,
    frame: window.top === window.self ? "top" : "iframe",
    host: location.hostname,
    href: location.href.slice(0, 120),
    enabled: extensionEnabled,
    passwordFields: pw.length,
    filledPassword: Array.from(pw).filter(el => el.value).length,
    forms: document.forms.length,
    lastCaptureAgo: lastCapture ? Date.now() - lastCapture.at : null,
    pending: !!peekPending(),
    scopeTag: scope === document ? "document" : (scope.tagName || "?"),
  });
  return true;
});

// 弹窗补救：登录后页面里密码框被清空（内网后台基本都是整页重载），
// 现场只剩 sessionStorage 里这份暂存 —— 让弹窗能取走它并写入。
chrome.runtime.onMessage.addListener((msg, sender, respond) => {
  if (!msg || msg.type !== "LP_TAKE_PENDING") return;
  const pending = peekPending();
  respond(pending ? { cred: pending, host: location.hostname } : null);
  return true;
});

chrome.runtime.onMessage.addListener((msg, sender, respond) => {
  if (!msg || msg.type !== "LP_CLEAR_PENDING") return;
  clearPending();
  respond({ ok: true });
  return true;
});

// 子框架（登录表单在 iframe 里）抓到的凭据经后台转过来，由顶层统一弹确认框：
// 只有顶层知道整页是否可见，也才不会把卡片画在一个 200×80 的小框里。
chrome.runtime.onMessage.addListener((msg, sender, respond) => {
  if (!msg || msg.type !== "FRAME_CRED") return;
  if (!extensionEnabled || !msg.cred || !msg.cred.password) return;
  const h = credHash(msg.cred);
  if (isHandled(h)) return;
  // 同一份凭据 15 秒内只提示一次：submit 与 pagehide 可能各转一次
  if (h === lastOfferHash && Date.now() - lastOfferAt < 15000) return;
  lastOfferHash = h;
  if (document.visibilityState === "hidden") {
    stashPending(msg.cred);
    return;
  }
  offerSave(msg.cred);
});

} // 顶层框架分支结束
