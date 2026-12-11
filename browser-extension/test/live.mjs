// 端到端：用扩展侧的真实加密实现去访问真实 Go 服务（由 core 测试拉起）。
// 用法：node live.mjs http://127.0.0.1:PORT <token>
//
// 输出可被 Go 测试断言的行；任何一步失败都以非零码退出。
import { createRequire } from 'node:module';

const require = createRequire(import.meta.url);
require(new URL('../chan.js', import.meta.url).pathname);
const C = globalThis.LPChan;

const base = process.argv[2];
const token = process.argv[3];
if (!base || !token) {
  console.error('用法: node live.mjs <base-url> <token>');
  process.exit(2);
}

async function call(method, path, bodyObj) {
  const noBody = method === 'GET' || method === 'HEAD';
  const nonce = C.randomNonce();
  const plain = C.encode(noBody || bodyObj === undefined ? '' : JSON.stringify(bodyObj));
  const sealed = await C.sealRequest(token, nonce, plain);

  const res = await fetch(base + path, {
    method,
    headers: {
      'X-LocalPass-Token': token,
      'X-LocalPass-Ext-Version': '2.1.19',
      'X-LP-Enc': 'v1',
      'X-LP-Nonce': C.b64url(nonce),
      'X-LP-Ts': String(Math.floor(Date.now() / 1000)),
      ...(noBody ? {} : { 'Content-Type': 'application/octet-stream' }),
    },
    ...(noBody ? {} : { body: C.b64url(sealed) }),
  });

  const raw = new Uint8Array(await res.arrayBuffer());
  const enc = res.headers.get('X-LP-Enc');
  if (!enc) {
    return { status: res.status, body: C.decode(raw), plaintext: true };
  }
  const resNonce = C.unb64url(res.headers.get('X-LP-Nonce'));
  const out = await C.openResponse(token, nonce, resNonce, C.unb64url(C.decode(raw)));
  return { status: res.status, body: C.decode(out), plaintext: false };
}

// 1) 读列表
const got = await call('GET', '/api/passwords?domain=a.com');
console.log(`GET ${got.status} encrypted=${!got.plaintext} body=${got.body}`);

// 2) 写一条
const saved = await call('POST', '/api/save', {
  id: 'from-e2e',
  type: 'password',
  title: 'E2E',
  url: 'https://a.com/login',
  username: 'alice',
  password: 'pw-e2e',
});
console.log(`POST ${saved.status} encrypted=${!saved.plaintext} body=${saved.body}`);

// 3) 重放同一个请求必须被拒绝
const nonce = C.randomNonce();
const sealed = await C.sealRequest(token, nonce, C.encode(''));
const headers = {
  'X-LocalPass-Token': token,
  'X-LP-Enc': 'v1',
  'X-LP-Nonce': C.b64url(nonce),
  'X-LP-Ts': String(Math.floor(Date.now() / 1000)),
};
await fetch(base + '/api/passwords?domain=a.com', { method: 'GET', headers });
const replay = await fetch(base + '/api/passwords?domain=a.com', { method: 'GET', headers });
const replayBody = await replay.text();
console.log(`REPLAY ${replay.status} ${replayBody}`);
