// Runs in the MAIN page context
(function() {
  if (!navigator.credentials) return;
  const originalCreate = navigator.credentials.create.bind(navigator.credentials);
  const originalGet = navigator.credentials.get.bind(navigator.credentials);

  function bufferToBase64url(buffer) {
    if (!buffer) return null;
    const bytes = new Uint8Array(buffer);
    let binary = '';
    for (let i = 0; i < bytes.byteLength; i++) {
      binary += String.fromCharCode(bytes[i]);
    }
    return btoa(binary).replace(/\+/g, '-').replace(/\//g, '_').replace(/=+$/, '');
  }
  
  function base64urlToBuffer(base64url) {
    const padding = '='.repeat((4 - base64url.length % 4) % 4);
    const base64 = (base64url + padding).replace(/\-/g, '+').replace(/_/g, '/');
    const rawData = atob(base64);
    const outputArray = new Uint8Array(rawData.length);
    for (let i = 0; i < rawData.length; ++i) {
      outputArray[i] = rawData.charCodeAt(i);
    }
    return outputArray.buffer;
  }

  // 请求关联 ID。本脚本运行在页面主世界：http://192.168.x.x 这类不安全上下文里
  // crypto.randomUUID 不存在，直接调用会让站点自己的通行密钥流程一起报错。
  function lpReqId() {
    if (typeof crypto.randomUUID === "function") return crypto.randomUUID();
    const b = crypto.getRandomValues(new Uint8Array(16));
    const h = Array.from(b, (x) => x.toString(16).padStart(2, "0")).join("");
    return `${h.slice(0, 8)}-${h.slice(8, 12)}-${h.slice(12, 16)}-${h.slice(16, 20)}-${h.slice(20)}`;
  }

  navigator.credentials.create = async function(options) {
    if (options.publicKey) {
      return new Promise((resolve, reject) => {
        const reqId = lpReqId();
        
        const handler = (event) => {
          if (event.data.type === "LP_WEBAUTHN_CREATE_RES" && event.data.reqId === reqId) {
            window.removeEventListener("message", handler);
            if (event.data.error) {
              if (event.data.error === "User cancelled" || event.data.error === "Fallback") {
                originalCreate(options).then(resolve).catch(reject);
              } else {
                reject(new Error(event.data.error));
              }
            } else {
              const res = event.data.data;
              resolve({
                id: res.id,
                rawId: base64urlToBuffer(res.rawId),
                type: res.type,
                response: {
                  clientDataJSON: base64urlToBuffer(res.response.clientDataJSON),
                  attestationObject: base64urlToBuffer(res.response.attestationObject),
                  getTransports: () => ["internal", "hybrid"]
                },
                getClientExtensionResults: () => ({})
              });
            }
          }
        };
        window.addEventListener("message", handler);

        // Send to content script
        window.postMessage({
          type: "LP_WEBAUTHN_CREATE_REQ",
          reqId: reqId,
          payload: {
            rpId: options.publicKey.rp.id || window.location.hostname,
            rpName: options.publicKey.rp.name,
            userId: bufferToBase64url(options.publicKey.user.id),
            userName: options.publicKey.user.name,
            userDisplayName: options.publicKey.user.displayName,
            challenge: bufferToBase64url(options.publicKey.challenge),
            origin: window.location.origin
          }
        }, "*");
      });
    }
    return originalCreate(options);
  };

  navigator.credentials.get = async function(options) {
    if (options.publicKey) {
      return new Promise((resolve, reject) => {
        const reqId = lpReqId();

        const handler = (event) => {
          if (event.data.type === "LP_WEBAUTHN_GET_RES" && event.data.reqId === reqId) {
            window.removeEventListener("message", handler);
            if (event.data.error) {
              if (event.data.error === "User cancelled" || event.data.error === "Fallback" || event.data.error === "No passkey found for this RP") {
                originalGet(options).then(resolve).catch(reject);
              } else {
                reject(new Error(event.data.error));
              }
            } else {
              const res = event.data.data;
              resolve({
                id: res.id,
                rawId: base64urlToBuffer(res.rawId),
                type: res.type,
                response: {
                  clientDataJSON: base64urlToBuffer(res.response.clientDataJSON),
                  authenticatorData: base64urlToBuffer(res.response.authenticatorData),
                  signature: base64urlToBuffer(res.response.signature),
                  userHandle: res.response.userHandle ? base64urlToBuffer(res.response.userHandle) : null
                },
                getClientExtensionResults: () => ({})
              });
            }
          }
        };
        window.addEventListener("message", handler);

        window.postMessage({
          type: "LP_WEBAUTHN_GET_REQ",
          reqId: reqId,
          payload: {
            rpId: options.publicKey.rpId || window.location.hostname,
            challenge: bufferToBase64url(options.publicKey.challenge),
            origin: window.location.origin
          }
        }, "*");
      });
    }
    return originalGet(options);
  };
})();
