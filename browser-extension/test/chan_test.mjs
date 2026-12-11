// 扩展侧加密通道的测试（node browser-extension/test/chan_test.mjs）。
//
// 重点是跨语言一致性：这里的常量与 core/cryptchan_test.go 的字面量相同，
// 任何一侧改了派生参数、info 字符串或 GCM 用法都会立刻失败。
import { createRequire } from 'node:module';
// Node 18+ 自带 WebCrypto（globalThis.crypto），chan.js 直接可用
const require = createRequire(import.meta.url);
require(new URL('../chan.js', import.meta.url).pathname);

const C = globalThis.LPChan;
const assert = (cond, msg) => {
  if (!cond) {
    console.error('❌ ' + msg);
    process.exit(1);
  }
};

const TOKEN = 'test-token';
const NONCE = new Uint8Array([0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11]);
const VEC_ROOT = '_QoMdjYIPWwmr8ypvRPr0HlbPej7ZYHQBJE-7la49tk';
const VEC_REQ = 'MfVatQidizypYk1cMpb4I1KXpaZt';

const root = await C.rootKey(TOKEN);
assert(C.b64url(root) === VEC_ROOT, `根密钥与 Go 侧不一致：${C.b64url(root)}`);

const ct = await C.sealRequest(TOKEN, NONCE, C.encode('hello'));
assert(C.b64url(ct) === VEC_REQ, `请求密文与 Go 侧不一致：${C.b64url(ct)}`);

// 往返：自己封的能自己开（同一请求 nonce 派生响应密钥）
const resNonce = C.randomNonce();
const root2 = await C.rootKey(TOKEN);
const kres = await C.hkdf32(root2, NONCE, 'lp-res');
const key = await crypto.subtle.importKey('raw', kres, { name: 'AES-GCM' }, false, ['encrypt']);
const sealedRes = new Uint8Array(
  await crypto.subtle.encrypt({ name: 'AES-GCM', iv: resNonce }, key, C.encode('{"ok":true}')),
);
const opened = await C.openResponse(TOKEN, NONCE, resNonce, sealedRes);
assert(C.decode(opened) === '{"ok":true}', '响应解密结果不对');

// 换个令牌就解不开：这是「没有配对令牌就拿不到明文」的核心保证
let wrongFailed = false;
try {
  await C.openResponse('other-token', NONCE, resNonce, sealedRes);
} catch {
  wrongFailed = true;
}
assert(wrongFailed, '错误令牌不应解密成功');

// base64url 往返
const bytes = C.randomNonce();
assert(C.b64url(C.unb64url(C.b64url(bytes))) === C.b64url(bytes), 'base64url 往返不一致');

console.log('✅ 扩展侧加密通道测试通过（跨语言向量一致）');
