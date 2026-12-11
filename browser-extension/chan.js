// LocalPass 扩展 ↔ 桌面端的应用层加密通道（前端实现）。
//
// 与 core/cryptchan.go 一一对应，改动必须两侧同步：
//   K     = HKDF-SHA256(ikm=令牌, salt=空, info="localpass-ext-v1")  32 字节
//   K_req = HKDF-SHA256(ikm=K,   salt=请求 nonce, info="lp-req")
//   K_res = HKDF-SHA256(ikm=K,   salt=请求 nonce, info="lp-res")
//
// 为什么要自己加密：桌面端只监听 127.0.0.1，但同机上的抓包工具、VPN/代理、
// 恶意浏览器扩展都能看到明文 HTTP；而浏览器又不信任回环地址上的自签证书，
// 所以只能在应用层做。
//
// 这个文件同时被 background.js（importScripts）和 Node 测试加载，因此写成
// 挂到全局对象上的普通脚本，不依赖任何打包器。
(function (root) {
  const INFO = 'localpass-ext-v1';
  const REQ_INFO = 'lp-req';
  const RES_INFO = 'lp-res';
  const NONCE_LEN = 12;

  const td = new TextEncoder();
  const te = new TextDecoder();

  function b64url(bytes) {
    let bin = '';
    for (let i = 0; i < bytes.length; i++) bin += String.fromCharCode(bytes[i]);
    return btoa(bin).replace(/\+/g, '-').replace(/\//g, '_').replace(/=+$/, '');
  }

  function unb64url(str) {
    const s = String(str || '').replace(/-/g, '+').replace(/_/g, '/');
    const pad = s + '='.repeat((4 - (s.length % 4)) % 4);
    const bin = atob(pad);
    const out = new Uint8Array(bin.length);
    for (let i = 0; i < bin.length; i++) out[i] = bin.charCodeAt(i);
    return out;
  }

  async function hkdf32(ikm, salt, info) {
    const base = await crypto.subtle.importKey('raw', ikm, 'HKDF', false, ['deriveBits']);
    const bits = await crypto.subtle.deriveBits(
      {
        name: 'HKDF',
        hash: 'SHA-256',
        // 空盐按 RFC 5869 补 HashLen 个 0，与 Go 的 hkdf 库一致
        salt: salt && salt.length ? salt : new Uint8Array(0),
        info: td.encode(info),
      },
      base,
      256,
    );
    return new Uint8Array(bits);
  }

  async function rootKey(token) {
    return hkdf32(td.encode(String(token || '').trim()), null, INFO);
  }

  async function aesKey(bytes, usage) {
    return crypto.subtle.importKey('raw', bytes, { name: 'AES-GCM' }, false, usage);
  }

  /** 加密请求体；plain 为空时也返回一个合法的空密文（GCM 的 tag 部分）。 */
  async function sealRequest(token, nonce, plain) {
    const root = await rootKey(token);
    const key = await aesKey(await hkdf32(root, nonce, REQ_INFO), ['encrypt']);
    const ct = await crypto.subtle.encrypt({ name: 'AES-GCM', iv: nonce }, key, plain || new Uint8Array(0));
    return new Uint8Array(ct);
  }

  /** 解密响应体。 */
  async function openResponse(token, reqNonce, resNonce, sealed) {
    const root = await rootKey(token);
    const key = await aesKey(await hkdf32(root, reqNonce, RES_INFO), ['decrypt']);
    const pt = await crypto.subtle.decrypt({ name: 'AES-GCM', iv: resNonce }, key, sealed);
    return new Uint8Array(pt);
  }

  function randomNonce() {
    return crypto.getRandomValues(new Uint8Array(NONCE_LEN));
  }

  root.LPChan = {
    INFO,
    NONCE_LEN,
    b64url,
    unb64url,
    hkdf32,
    rootKey,
    sealRequest,
    openResponse,
    randomNonce,
    decode: (bytes) => te.decode(bytes),
    encode: (str) => td.encode(str),
  };
})(typeof self !== 'undefined' ? self : globalThis);
