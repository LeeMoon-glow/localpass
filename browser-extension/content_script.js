// LocalPass Content Script
// 原生表单注入、悬浮菜单与 WebAuthn 拦截

const domain = window.location.hostname;
let activeInput = null;
let shadowContainer = null;
let credentialsCache = null;

// ================= UI Helpers =================
function createShadowHost() {
  const host = document.createElement('div');
  host.style.position = 'fixed';
  host.style.top = '20px';
  host.style.right = '20px';
  host.style.zIndex = '2147483647';
  document.body.appendChild(host);
  return host;
}

let toastHost = null;
function getToastHost() {
  if (!toastHost) {
    toastHost = createShadowHost();
    toastHost.attachShadow({ mode: 'open' });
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
    opacity: 0;
    transform: translateX(100%);
    transition: all 0.3s cubic-bezier(0.175, 0.885, 0.32, 1.275);
  `;
  toast.innerText = message;
  root.appendChild(toast);
  
  requestAnimationFrame(() => {
    toast.style.opacity = '1';
    toast.style.transform = 'translateX(0)';
  });
  
  if (duration > 0) {
    setTimeout(() => {
      toast.style.opacity = '0';
      toast.style.transform = 'translateX(100%)';
      setTimeout(() => toast.remove(), 300);
    }, duration);
  }
}

function showConfirmDialog(title, desc, onAllow, onDeny) {
  const host = getToastHost();
  const root = host.shadowRoot;
  const dialog = document.createElement('div');
  dialog.style.cssText = `
    background: #1e1e24;
    border: 1px solid rgba(255, 255, 255, 0.1);
    color: white;
    padding: 16px;
    border-radius: 12px;
    margin-bottom: 10px;
    font-family: system-ui, sans-serif;
    width: 300px;
    box-shadow: 0 10px 25px rgba(0,0,0,0.5);
    opacity: 0;
    transform: translateX(100%);
    transition: all 0.3s cubic-bezier(0.175, 0.885, 0.32, 1.275);
  `;
  
  dialog.innerHTML = `
    <div style="font-weight: 600; font-size: 15px; margin-bottom: 8px; color: #10b981;">🛡️ ${title}</div>
    <div style="font-size: 13px; color: #9ca3af; margin-bottom: 16px;">${desc}</div>
    <div style="display: flex; gap: 8px; justify-content: flex-end;">
      <button id="lp-deny" style="padding: 6px 12px; border-radius: 6px; border: none; background: rgba(255,255,255,0.1); color: white; cursor: pointer;">拒绝</button>
      <button id="lp-allow" style="padding: 6px 12px; border-radius: 6px; border: none; background: #10b981; color: white; cursor: pointer; font-weight: 500;">允许</button>
    </div>
  `;
  
  dialog.querySelector('#lp-allow').onclick = () => { close(); onAllow(); };
  dialog.querySelector('#lp-deny').onclick = () => { close(); onDeny(); };
  
  root.appendChild(dialog);
  
  requestAnimationFrame(() => {
    dialog.style.opacity = '1';
    dialog.style.transform = 'translateX(0)';
  });
  
  function close() {
    dialog.style.opacity = '0';
    dialog.style.transform = 'translateX(100%)';
    setTimeout(() => dialog.remove(), 300);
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
    width: 300px;
    box-shadow: 0 10px 25px rgba(0,0,0,0.5);
    opacity: 0;
    transform: translateX(100%);
    transition: all 0.3s cubic-bezier(0.175, 0.885, 0.32, 1.275);
    overflow: hidden;
  `;
  
  let listHtml = passkeys.map((p, i) => `
    <div class="lp-pk-item" data-idx="${i}" style="padding: 12px 16px; cursor: pointer; border-bottom: 1px solid rgba(255,255,255,0.05); transition: background 0.2s;">
      <div style="font-size: 14px; font-weight: 500;">${p.username || '无账号名'}</div>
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
  
  requestAnimationFrame(() => {
    dialog.style.opacity = '1';
    dialog.style.transform = 'translateX(0)';
  });
  
  function close() {
    dialog.style.opacity = '0';
    dialog.style.transform = 'translateX(100%)';
    setTimeout(() => dialog.remove(), 300);
  }
}

// ================= WebAuthn Intercept =================
const script = document.createElement('script');
script.src = chrome.runtime.getURL('webauthn_inject.js');
script.onload = function() { this.remove(); };
(document.head || document.documentElement).appendChild(script);

window.addEventListener("message", (event) => {
  if (event.source !== window || !event.data || !event.data.type) return;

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
            () => executeWebAuthnGet(event, null),
            () => window.postMessage({ type: "LP_WEBAUTHN_GET_RES", reqId: event.data.reqId, error: "User cancelled" }, "*")
          );
        } else if (passkeys.length === 1) {
          showConfirmDialog("使用通行密钥登录", `以 ${passkeys[0].username} 身份登录 ${event.data.payload.rpId}？`,
            () => executeWebAuthnGet(event, passkeys[0]),
            () => window.postMessage({ type: "LP_WEBAUTHN_GET_RES", reqId: event.data.reqId, error: "User cancelled" }, "*")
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

function executeWebAuthnGet(event, selectedPasskey) {
  const payload = event.data.payload;
  if (selectedPasskey && selectedPasskey.passkey && selectedPasskey.passkey.credentialId) {
    payload.credentialId = selectedPasskey.passkey.credentialId;
  }
  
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
}

// ================= Autofill =================
function initAutofill() {
  document.addEventListener('focusin', handleFocus);
  document.addEventListener('click', handleClickOutside);
}

function handleFocus(e) {
  const target = e.target;
  if (target.tagName === 'INPUT' && (target.type === 'password' || target.type === 'text' || target.type === 'email')) {
    if (target.type !== 'password') {
      const form = target.closest('form');
      if (!form || !form.querySelector('input[type="password"]')) return;
    }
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
    if (response && response.success && response.data.length > 0) {
      credentialsCache = response.data;
      showMenu(inputEl, credentialsCache.filter(c => c.type === 'password'));
    } else {
      credentialsCache = [];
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
  
  const shadowRoot = shadowContainer.attachShadow({ mode: 'closed' });
  
  const style = document.createElement('style');
  style.textContent = `
    .lp-menu { background: #1e1e24; border: 1px solid rgba(255, 255, 255, 0.1); border-radius: 8px; box-shadow: 0 10px 25px rgba(0,0,0,0.5); font-family: system-ui, sans-serif; width: 250px; overflow: hidden; color: #fff; }
    .lp-header { padding: 8px 12px; font-size: 12px; color: #9ca3af; background: rgba(0,0,0,0.2); border-bottom: 1px solid rgba(255,255,255,0.05); }
    .lp-item { padding: 10px 12px; cursor: pointer; transition: background 0.15s; }
    .lp-item:hover { background: rgba(255,255,255,0.1); }
    .lp-title { font-size: 14px; font-weight: 500; margin-bottom: 2px; }
    .lp-username { font-size: 12px; color: #9ca3af; }
  `;
  shadowRoot.appendChild(style);
  
  const menu = document.createElement('div');
  menu.className = 'lp-menu';
  
  const header = document.createElement('div');
  header.className = 'lp-header';
  header.innerHTML = `🛡️ 发现 ${credentials.length} 个账号`;
  menu.appendChild(header);
  
  credentials.forEach(cred => {
    const item = document.createElement('div');
    item.className = 'lp-item';
    item.innerHTML = `
      <div class="lp-title">${cred.title || domain}</div>
      <div class="lp-username">${cred.username || '无账号名'}</div>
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
}

function fillCredentials(cred) {
  if (!activeInput) return;
  const form = activeInput.closest('form');
  let userInp = null, passInp = null;
  
  if (form) {
    userInp = form.querySelector('input[type="text"], input[type="email"]');
    passInp = form.querySelector('input[type="password"]');
  } else {
    if (activeInput.type === 'password') passInp = activeInput;
    else userInp = activeInput;
  }
  
  if (userInp && cred.username) {
    userInp.value = cred.username;
    dispatchEvents(userInp);
    userInp.style.boxShadow = '0 0 0 2px #3b82f6 inset';
  }
  if (passInp && cred.password) {
    passInp.value = cred.password;
    dispatchEvents(passInp);
    passInp.style.boxShadow = '0 0 0 2px #3b82f6 inset';
  }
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

initAutofill();

// ================= Auto-Save (Silent) =================
document.addEventListener("submit", (e) => {
  const form = e.target;
  const passwordInput = form.querySelector('input[type="password"]');
  
  if (passwordInput && passwordInput.value && !passwordInput.style.boxShadow.includes('#3b82f6')) {
    const textInputs = form.querySelectorAll('input[type="text"], input[type="email"]');
    const username = textInputs.length > 0 ? textInputs[0].value : "";
    
    const newCred = {
      id: crypto.randomUUID(),
      title: document.title || domain,
      url: window.location.href,
      username: username,
      password: passwordInput.value,
      type: "password"
    };
    
    chrome.runtime.sendMessage({ type: "SAVE_PASSWORD", payload: newCred }, (res) => {
      // 即使页面跳转，如果 content_script 还活着，会执行这里
      if (res && res.success) {
        showToast("✅ LocalPass: 已自动记录此账号", 3000);
      }
    });
  }
});
