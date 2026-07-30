// Background service worker to act as a proxy between Content Script and Local App
// This avoids CORS issues if the content script were to fetch directly on some sites with strict CSP.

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

// --- Offline Queue Management ---
async function saveOfflinePassword(payload) {
  const encrypted = await encryptData(JSON.stringify(payload));
  const result = await chrome.storage.local.get("offline_queue");
  const queue = result.offline_queue || [];
  queue.push(encrypted);
  await chrome.storage.local.set({ offline_queue: queue });
}

async function syncOfflinePasswords() {
  const result = await chrome.storage.local.get("offline_queue");
  const queue = result.offline_queue || [];
  if (queue.length === 0) return;

  let remainingQueue = [];
  let serverDown = false;

  for (let i = 0; i < queue.length; i++) {
    const encryptedItem = queue[i];
    if (serverDown) {
      remainingQueue.push(encryptedItem);
      continue;
    }
    
    try {
      const decryptedStr = await decryptData(encryptedItem);
      const payload = JSON.parse(decryptedStr);
      
      const res = await fetch("http://127.0.0.1:4848/api/save", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify(payload)
      });
      
      if (!res.ok) {
        throw new Error("Sync returned non-200");
      }
    } catch (e) {
      serverDown = true;
      remainingQueue.push(encryptedItem);
    }
  }
  
  if (remainingQueue.length !== queue.length) {
    await chrome.storage.local.set({ offline_queue: remainingQueue });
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
  if (request.type === "FETCH_PASSWORDS") {
    fetch(`http://127.0.0.1:4848/api/passwords?domain=${encodeURIComponent(request.domain)}`)
      .then(res => {
        if (!res.ok) throw new Error("LocalPass desktop app is locked or not running.");
        return res.json();
      })
      .then(data => sendResponse({ success: true, data }))
      .catch(err => sendResponse({ success: false, error: err.message }));
    
    return true; // Keep message channel open for async response
  }

  if (request.type === "SAVE_PASSWORD") {
    fetch("http://127.0.0.1:4848/api/save", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(request.payload)
    })
      .then(res => res.json())
      .then(data => sendResponse({ success: true }))
      .catch(async err => {
        try {
          await saveOfflinePassword(request.payload);
          sendResponse({ success: true, offline: true });
        } catch (e) {
          sendResponse({ success: false, error: "Offline save failed" });
        }
      });
      
    return true;
  }

  if (request.type === "WEBAUTHN_CREATE") {
    fetch("http://127.0.0.1:4848/api/webauthn/create", {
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
    fetch("http://127.0.0.1:4848/api/webauthn/get", {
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

  if (request.type === "VERIFY_AUTH") {
    fetch("http://127.0.0.1:4848/api/verify", {
      method: "POST"
    })
      .then(res => {
        if (!res.ok) throw new Error("Verification failed");
        return res.json();
      })
      .then(data => sendResponse({ success: true }))
      .catch(err => sendResponse({ success: false, error: err.message }));
      
    return true;
  }
});
