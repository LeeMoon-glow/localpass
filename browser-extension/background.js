// Background service worker to act as a proxy between Content Script and Local App
// This avoids CORS issues if the content script were to fetch directly on some sites with strict CSP.

// 与桌面端通信走应用层加密（见 chan.js / core/cryptchan.go）：
// 回环 HTTP 对同机的抓包工具、代理、其它扩展都是明文的，只有把载荷加密，
// 抓到的才只是密文。密钥由配对令牌派生，没有令牌就解不开。
importScripts('chan.js');

// /api/verify 签发的短时二次验证凭证（60 秒有效），仅保存在 service worker 内存中，
// 不写入 storage、不进入网页上下文；Passkey 签名前必须持有它。
let lastVerifyProof = "";

async function ensureVerifyProof() {
  if (lastVerifyProof) return lastVerifyProof;
  const res = await lpFetch("/api/verify", { method: "POST" });
  if (!res.ok) throw new Error("需要系统指纹/密码验证后才能使用通行密钥");
  const data = await res.json();
  lastVerifyProof = data && typeof data.proof === "string" ? data.proof : "";
  if (!lastVerifyProof) throw new Error("桌面端未返回有效的二次验证凭证");
  return lastVerifyProof;
}

// --- Crypto Utilities for Offline Storage ---
async function getOrCreateKey() {
  const result = await chrome.storage.local.get("offline_sync_key");
  if (result.offline_sync_key) {
    const rawKey = new Uint8Array(result.offline_sync_key);
    return await crypto.subtle.importKey(
      "raw", rawKey, { name: "AES-GCM" }, false, ["encrypt", "decrypt"]
    );
  } else {
    const key = await crypto.subtle.generateKey(
      { name: "AES-GCM", length: 256 }, true, ["encrypt", "decrypt"]
    );
    const rawKey = await crypto.subtle.exportKey("raw", key);
    await chrome.storage.local.set({ offline_sync_key: Array.from(new Uint8Array(rawKey)) });
    return key;
  }
}

async function encryptData(dataStr) {
  const key = await getOrCreateKey();
  const iv = crypto.getRandomValues(new Uint8Array(12));
  const encoded = new TextEncoder().encode(dataStr);
  const ciphertext = await crypto.subtle.encrypt({ name: "AES-GCM", iv: iv }, key, encoded);
  return {
    iv: Array.from(iv),
    data: Array.from(new Uint8Array(ciphertext))
  };
}

async function decryptData(encryptedObj) {
  const key = await getOrCreateKey();
  const iv = new Uint8Array(encryptedObj.iv);
  const ciphertext = new Uint8Array(encryptedObj.data);
  const decrypted = await crypto.subtle.decrypt({ name: "AES-GCM", iv: iv }, key, ciphertext);
  return new TextDecoder().decode(decrypted);
}

// --- Local Pass Request Helper ---
// 桌面端可能没启动/已锁定/无响应，统一 4 秒超时，避免请求悬挂导致页面弹窗永远等不到结果
const LP_BASE = "http://127.0.0.1:4848";
const LP_TIMEOUT = 4000;

// 桌面端要求数据接口带令牌：只监听回环挡不住同机进程和网页，令牌才是准入门槛。
// 令牌同时是加密通道的根密钥 —— 抓到流量也解不开。
async function lpToken() {
  const { extension_token } = await chrome.storage.local.get("extension_token");
  return (extension_token || "").trim();
}

// 把明文响应包成「像 Response」的小对象：调用方用到的只有 ok / status / text() / json()。
async function lpWrapResponse(res, token, reqNonce) {
  const bodyText = (async () => {
    const raw = new Uint8Array(await res.arrayBuffer());
    if (!res.headers.get("X-LP-Enc")) {
      // 明文响应只有两种：/api/status，或服务端在解密前就拒绝了（bad-enc: …）
      return LPChan.decode(raw);
    }
    // 响应体是 base64url 文本，先解码成密文字节再解密
    const sealed = LPChan.unb64url(LPChan.decode(raw));
    const resNonce = LPChan.unb64url(res.headers.get("X-LP-Nonce") || "");
    return LPChan.decode(await LPChan.openResponse(token, reqNonce, resNonce, sealed));
  })();
  return {
    ok: res.ok,
    status: res.status,
    headers: res.headers,
    text: () => bodyText,
    json: async () => JSON.parse(await bodyText),
  };
}

async function lpFetch(path, options = {}) {
  const ctrl = new AbortController();
  const timer = setTimeout(() => ctrl.abort(), LP_TIMEOUT);
  try {
    const token = await lpToken();
    const method = (options.method || "GET").toUpperCase();
    const headers = { ...(options.headers || {}) };
    if (token) headers["X-LocalPass-Token"] = token;
    // 自报版本：桌面端据此告诉用户「浏览器里跑的是不是最新那份插件」
    try {
      headers["X-LocalPass-Ext-Version"] = chrome.runtime.getManifest().version;
    } catch (e) { /* 老上下文忽略 */ }

    // fetch 禁止 GET/HEAD 带 body，这类请求也没有明文要保护；
    // 响应照样加密，防重放仍靠 nonce + 时间戳。
    const noBody = method === "GET" || method === "HEAD";
    const plain = LPChan.encode(!noBody && typeof options.body === "string" ? options.body : "");

    const nonce = LPChan.randomNonce();
    const sealed = await LPChan.sealRequest(token, nonce, plain);

    headers["X-LP-Enc"] = "v1";
    headers["X-LP-Nonce"] = LPChan.b64url(nonce);
    headers["X-LP-Ts"] = String(Math.floor(Date.now() / 1000));
    if (!noBody) headers["Content-Type"] = "application/octet-stream";

    const init = { method, headers, signal: ctrl.signal };
    // 请求体同样用 base64url 文本传：服务端按 base64 解，也便于日志里认出「这是一段密文」
    if (!noBody) init.body = LPChan.b64url(sealed);
    const res = await fetch(LP_BASE + path, init);
    return await lpWrapResponse(res, token, nonce);
  } finally {
    clearTimeout(timer);
  }
}

// 永久性失败：重试多少次都一样，不该进离线队列装作「稍后会同步」。
// 401 令牌不对 / 403 来源被拒 / 400 载荷被拒 / 409 冲突 —— 必须立刻告诉用户。
const LP_PERMANENT_STATUS = new Set([400, 401, 403, 409]);

function describeFailure(status, detail) {
  const body = String(detail || "").toLowerCase();
  if (/locked|未解锁/.test(body)) return "桌面端已锁定，解锁后会自动写入";
  if (/bad-enc/.test(body)) {
    return "加密通道建立失败：" + body.replace(/^bad-enc:\s*/, "") + "（请更新浏览器扩展后重试）";
  }
  if (status === 426) return "浏览器扩展版本过旧，请在桌面端「浏览器插件」页重新提取并加载";
  if (status === 401) return "令牌不对或未配对：请到插件弹窗重新粘贴配对令牌";
  if (status === 403) return "来源被拒：请在扩展弹窗里操作，或重新加载扩展";
  if (status === 409) return "已存在同站点同账号的条目，需先在桌面端处理冲突";
  if (status === 400) return "服务端拒绝该请求：参数不合法";
  if (status >= 500) return "桌面端写入失败（HTTP " + status + "）";
  return "桌面端返回 HTTP " + status;
}

// 把最近的失败原因留在 storage 里，弹窗能显示，用户不用开控制台也知道为什么没存上
async function noteFailure(reason) {
  try {
    await chrome.storage.local.set({ last_save_error: reason || "", last_save_error_at: Date.now() });
  } catch (e) {
    // storage 失败不影响主流程
  }
}

// --- Offline Queue Management ---
// 只在「桌面端暂时不可用」时暂存：锁定、5xx、连不上。
// 队列上限 200：异常情况下别把 storage 撑爆。
const OFFLINE_QUEUE_LIMIT = 200;

async function saveOfflinePassword(payload) {
  const encrypted = await encryptData(JSON.stringify(payload));
  const result = await chrome.storage.local.get("offline_queue");
  const queue = result.offline_queue || [];
  queue.push(encrypted);
  const trimmed = queue.length > OFFLINE_QUEUE_LIMIT ? queue.slice(-OFFLINE_QUEUE_LIMIT) : queue;
  await chrome.storage.local.set({ offline_queue: trimmed });
}

async function syncOfflinePasswords() {
  const result = await chrome.storage.local.get("offline_queue");
  const queue = result.offline_queue || [];
  if (queue.length === 0) return;

  const remaining = [];
  let serverDown = false;
  let dropped = 0;
  let lastReason = "";

  for (const encryptedItem of queue) {
    if (serverDown) {
      remaining.push(encryptedItem);
      continue;
    }

    let payload;
    try {
      payload = JSON.parse(await decryptData(encryptedItem));
    } catch (e) {
      dropped++;
      lastReason = "暂存条目无法解密，已丢弃";
      continue;
    }

    try {
      const res = await lpFetch("/api/save", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify(payload)
      });

      if (res.ok) continue;

      const detail = await res.text().catch(() => "");
      const reason = describeFailure(res.status, detail);
      const retryable = res.status >= 500 && !LP_PERMANENT_STATUS.has(res.status);
      if (!retryable) {
        // 401/403/400/409：再试一万次也一样，留着只会把队列卡成黑洞
        dropped++;
        lastReason = reason;
        continue;
      }
      serverDown = true;
      lastReason = reason;
      remaining.push(encryptedItem);
    } catch (e) {
      serverDown = true;
      lastReason = "连不上桌面端";
      remaining.push(encryptedItem);
    }
  }

  if (remaining.length !== queue.length) {
    await chrome.storage.local.set({ offline_queue: remaining });
  }
  if (dropped > 0) {
    await noteFailure(lastReason + "（已丢弃 " + dropped + " 条写不进去的暂存）");
  } else if (remaining.length === 0 && queue.length > 0) {
    await noteFailure("");
  }
}

// Set up alarm for periodic sync (e.g. every 1 minute)
chrome.alarms.create("syncOffline", { periodInMinutes: 1 });
chrome.alarms.onAlarm.addListener((alarm) => {
  if (alarm.name === "syncOffline") {
    syncOfflinePasswords();
  }
});

// Run once on initialization
syncOfflinePasswords();

chrome.runtime.onMessage.addListener((request, sender, sendResponse) => {
  chrome.storage.local.get("lp_enabled", (r) => {
    if (r.lp_enabled === false) {
      sendResponse({ success: false, error: "disabled" });
      return;
    }
    handleMessage(request, sender, sendResponse);
  });
  return true; // Keep message channel open for async response
});

function handleMessage(request, sender, sendResponse) {
  // 页面里有「未保存的账号」：点亮工具栏角标。
  // 页面内的弹窗会被站点重绘/样式干掉，角标在页面之外，用户一定能看见。
  if (request.type === "PENDING_STATE") {
    try {
      if (request.has) {
        chrome.action.setBadgeBackgroundColor({ color: "#10b981" });
        chrome.action.setBadgeText({ text: "1" });
        chrome.action.setTitle({ title: "LocalPass：有账号待保存，点开确认" });
      } else {
        chrome.action.setBadgeText({ text: "" });
        chrome.action.setTitle({ title: "LocalPass" });
      }
    } catch (e) { /* 老版本 Chrome 忽略 */ }
    sendResponse({ success: true });
    return;
  }

  // 子框架抓到的凭据：转给该标签页的顶层框架，由顶层统一弹保存确认框
  if (request.type === "FRAME_CRED") {
    const tabId = sender && sender.tab && sender.tab.id;
    if (tabId != null && request.cred && request.cred.password) {
      chrome.tabs.sendMessage(
        tabId,
        { type: "FRAME_CRED", cred: request.cred },
        { frameId: 0 },
        () => { void chrome.runtime.lastError; }
      );
    }
    sendResponse({ success: true });
    return;
  }

  if (request.type === "FETCH_PASSWORDS") {
    lpFetch(`/api/passwords?domain=${encodeURIComponent(request.domain)}`)
      .then(res => {
        if (res.status === 401) throw new Error("未授权：请在扩展弹窗填入配对令牌，或确认桌面端已解锁");
        if (!res.ok) throw new Error("本地服务返回 HTTP " + res.status);
        return res.json();
      })
      .then(data => sendResponse({ success: true, data }))
      .catch(err => sendResponse({ success: false, error: err.message }));
    
    return true; // Keep message channel open for async response
  }

  if (request.type === "SAVE_PASSWORD") {
    lpFetch("/api/save", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(request.payload)
    })
      .then(async res => {
        if (res.ok) {
          await chrome.storage.local.set({ last_save_error: "", last_save_error_at: Date.now() });
          sendResponse({ success: true });
          return;
        }
        const detail = await res.text().catch(() => "");
        const reason = describeFailure(res.status, detail);
        const retryable = res.status >= 500 && !LP_PERMANENT_STATUS.has(res.status);

        // 令牌错/来源拒/载荷拒/冲突：重试不会变好，宁可报错也不能假装存上了
        if (!retryable) {
          await noteFailure(reason);
          sendResponse({ success: false, error: reason, status: res.status });
          return;
        }

        // 桌面端锁定 / 5xx：先加密暂存，解锁或服务恢复后由 syncOfflinePasswords 补写
        try {
          await saveOfflinePassword(request.payload);
          await noteFailure(reason);
          sendResponse({ success: true, offline: true, reason: reason });
        } catch (e) {
          await noteFailure("写入暂存队列失败：" + String(e));
          sendResponse({ success: false, error: "写入暂存队列失败：" + String(e) });
        }
      })
      .catch(async err => {
        // 网络层失败：桌面端没启动、端口不对、扩展没有该端口的 host 权限
        const reason = "连不上桌面端（" + (err && err.name === "AbortError" ? "请求超时" : String(err).slice(0, 80)) + "）";
        try {
          await saveOfflinePassword(request.payload);
          await noteFailure(reason);
          sendResponse({ success: true, offline: true, reason: reason });
        } catch (e) {
          await noteFailure(reason);
          sendResponse({ success: false, error: reason + "，离线暂存也失败" });
        }
      });

    return true;
  }

  if (request.type === "SYNC_OFFLINE") {
    syncOfflinePasswords()
      .then(async () => {
        const r = await chrome.storage.local.get(["offline_queue", "last_save_error"]);
        sendResponse({
          success: true,
          remaining: (r.offline_queue || []).length,
          error: r.last_save_error || ""
        });
      })
      .catch(e => sendResponse({ success: false, error: String(e) }));
    return true;
  }

  // 二次校验：只有来自 rpId 所属站点的请求才能创建/使用 Passkey。
  // content_script 已做一次校验，这里用 sender.origin 兜底，避免消息在扩展内部被伪造。
  function validWebAuthnSender(sender, payload) {
    if (!sender || !payload || typeof payload.rpId !== 'string' || !payload.rpId) return false;
    try {
      const host = new URL(sender.origin || '').hostname.toLowerCase();
      const rp = payload.rpId.toLowerCase();
      return !!host && (host === rp || host.endsWith('.' + rp));
    } catch (e) {
      return false;
    }
  }

  if (request.type === "WEBAUTHN_CREATE") {
    if (!validWebAuthnSender(sender, request.payload)) {
      sendResponse({ success: false, error: "Invalid WebAuthn origin" });
      return true;
    }
    lpFetch("/api/webauthn/create", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(request.payload)
    })
      .then(res => res.json())
      .then(data => {
        if (data.error) throw new Error(data.error);
        sendResponse({ success: true, data: data });
      })
      .catch(err => sendResponse({ success: false, error: err.message }));
      
    return true;
  }

  if (request.type === "WEBAUTHN_GET") {
    if (!validWebAuthnSender(sender, request.payload)) {
      sendResponse({ success: false, error: "Invalid WebAuthn origin" });
      return true;
    }
    (async () => {
      try {
        const verifyProof = await ensureVerifyProof();
        const body = JSON.stringify(Object.assign({}, request.payload, { verifyProof }));
        const res = await lpFetch("/api/webauthn/get", {
          method: "POST",
          headers: { "Content-Type": "application/json" },
          body
        });
        const data = await res.json();
        if (!res.ok || data.error) throw new Error(data.error || "通行密钥签名失败");
        sendResponse({ success: true, data: data });
      } catch (err) {
        // 凭证过期或被拒时清空缓存，下次操作重新触发验证
        if (/二次验证|验证凭证/.test(String(err && err.message || ""))) lastVerifyProof = "";
        sendResponse({ success: false, error: String(err && err.message || err) });
      }
    })();
    return true;
  }

  // 弹窗里校验令牌：同样走加密通道，避免把「带令牌的明文请求」留在页面上下文里
  if (request.type === "VERIFY_TOKEN") {
    lpFetch("/api/passwords?domain=example.com")
      .then((res) => sendResponse({ success: res.ok, status: res.status }))
      .catch((err) => sendResponse({ success: false, error: String(err && err.message || err) }));
    return true;
  }

  if (request.type === "VERIFY_AUTH") {
    lpFetch("/api/verify", {
      method: "POST"
    })
      .then(res => {
        if (!res.ok) throw new Error("Verification failed");
        return res.json();
      })
      .then(data => {
        lastVerifyProof = data && typeof data.proof === "string" ? data.proof : "";
        sendResponse({ success: true, proof: lastVerifyProof });
      })
      .catch(err => sendResponse({ success: false, error: err.message }));

    return true;
  }
}
