#!/usr/bin/env node
// 词表覆盖率检查：源码里每一处 tr("…") 都必须在 frontend/src/i18n/en.ts 里有词条。
//
// 为什么只用正则而不用 TypeScript 编译器：CI 的 verify job 不装前端依赖，
// 这里不能依赖 node_modules。项目里的调用写法统一（tr("…")），正则够用；
// 有插值的调用形如 tr('… {n} …', { n })，key 取引号里的模板本身。
//
// 退出码：0 全覆盖 / 1 有缺失（并列出 key）
import fs from 'node:fs';
import path from 'node:path';

const ROOT = path.resolve(process.cwd());
const SRC = path.join(ROOT, 'frontend', 'src');
const DICT = path.join(SRC, 'i18n', 'en.ts');

function walk(dir, out = []) {
  for (const e of fs.readdirSync(dir, { withFileTypes: true })) {
    const p = path.join(dir, e.name);
    if (e.isDirectory()) {
      if (p !== path.join(SRC, 'i18n')) walk(p, out);
    } else if (/\.tsx?$/.test(p)) out.push(p);
  }
  return out;
}

const unescape = (s) => s.replace(/\\"/g, '"').replace(/\\'/g, "'").replace(/\\\\/g, '\\');

// 源码里用到的 key
const used = new Map(); // key -> 首次出现的文件:行
for (const file of walk(SRC)) {
  const text = fs.readFileSync(file, 'utf8');
  const re = /\btr\(\s*(?:"((?:[^"\\]|\\.)*)"|'((?:[^'\\]|\\.)*)')/g;
  let m;
  while ((m = re.exec(text))) {
    const key = unescape(m[1] ?? m[2]);
    if (!used.has(key)) {
      const line = text.slice(0, m.index).split('\n').length;
      used.set(key, `${path.relative(ROOT, file)}:${line}`);
    }
  }
}

// 词表里已有的 key
const dict = fs.readFileSync(DICT, 'utf8');
const have = new Set();
for (const m of dict.matchAll(/^\s*'((?:[^'\\]|\\.)*)'\s*:/gm)) have.add(unescape(m[1]));

const missing = [...used.keys()].filter((k) => !have.has(k));
if (missing.length === 0) {
  console.log(`✅ 词表齐全：${used.size} 个 key`);
  process.exit(0);
}

console.error(`❌ ${missing.length} 个文案缺少英文词条（共 ${used.size} 个 key）：`);
for (const k of missing) console.error(`  ${used.get(k)}  ${k}`);
process.exit(1);
