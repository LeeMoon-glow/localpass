import { useEffect, useState } from 'react';
import { GetFavicon } from '../../wailsjs/go/main/App';
import { Avatar } from './ui';

/**
 * 站点图标：
 *  - 有网址 → 由主进程按站点取图标（本地缓存），取到就显示图标
 *  - 无网址 / 取不到 / 图片坏了 → 回退到原有的首字母色块
 * 请求结果在模块级缓存，同一站点在本次会话内只取一次。
 */

const memo = new Map<string, string>();
const inflight = new Map<string, Promise<string>>();

const PREF_KEY = 'lp-favicon';
const CHANGE_EVENT = 'lp-favicon-change';

/** 是否允许按网址向站点取图标（默认开启） */
export function faviconEnabled(): boolean {
  try {
    return localStorage.getItem(PREF_KEY) !== 'off';
  } catch {
    return true;
  }
}

export function setFaviconEnabled(on: boolean) {
  try {
    localStorage.setItem(PREF_KEY, on ? 'on' : 'off');
  } catch {
    /* 忽略 */
  }
  memo.clear();
  window.dispatchEvent(new Event(CHANGE_EVENT));
}

/** 清掉会话级缓存并让所有图标重新取一次 */
export function refreshFavicons() {
  memo.clear();
  window.dispatchEvent(new Event(CHANGE_EVENT));
}

/** 从任意写法的网址里取出主机名（去掉 www.，作为缓存键） */
export function siteHost(raw?: string): string {
  if (!raw) return '';
  const v = raw.trim();
  if (!v) return '';
  // 先做形态判断：银行卡条目的 url 存的是「09/28」这类有效期，
  // 直接丢给 new URL 会被规范成 0.0.0.9 这种 IP，白跑一次网络。
  const stripped = v.replace(/^[a-z][a-z0-9+.-]*:\/\//i, '');
  const head = stripped.split(/[/?#]/)[0];
  if (!head.includes('.') || /\s/.test(v)) return '';
  try {
    const u = new URL(`https://${stripped}`);
    const host = u.hostname.replace(/^www\./i, '').toLowerCase();
    return host.includes('.') ? host : '';
  } catch {
    return '';
  }
}

function requestIcon(raw: string, host: string): Promise<string> {
  const running = inflight.get(host);
  if (running) return running;

  const p = GetFavicon(raw)
    .catch(() => '')
    .then((uri) => {
      const value = uri || '';
      // 只记住成功结果：空值可能只是这次排队超时，下次挂载应再试一次
      if (value) memo.set(host, value);
      return value;
    })
    .finally(() => {
      inflight.delete(host);
    });

  inflight.set(host, p);
  return p;
}

export default function Favicon({
  item,
  size = 30,
  fontSize,
}: {
  item: { title?: string; url?: string };
  size?: number;
  fontSize?: number;
}) {
  const host = siteHost(item.url);
  const [src, setSrc] = useState(() => (host && faviconEnabled() ? memo.get(host) ?? '' : ''));
  const [broken, setBroken] = useState(false);
  const [nonce, setNonce] = useState(0);

  useEffect(() => {
    const bump = () => setNonce((n) => n + 1);
    window.addEventListener(CHANGE_EVENT, bump);
    return () => window.removeEventListener(CHANGE_EVENT, bump);
  }, []);

  useEffect(() => {
    setBroken(false);
    if (!host || !faviconEnabled()) {
      setSrc('');
      return;
    }
    const cached = memo.get(host);
    if (cached !== undefined) {
      setSrc(cached);
      return;
    }
    let alive = true;
    requestIcon(item.url || host, host).then((uri) => {
      if (alive) setSrc(uri);
    });
    return () => {
      alive = false;
    };
  }, [host, item.url, nonce]);

  if (!src || broken) {
    return <Avatar item={item} size={size} fontSize={fontSize} />;
  }

  return (
    <span
      className="favicon"
      aria-hidden="true"
      style={{ width: size, height: size, borderRadius: Math.round(size * 0.29) }}
    >
      <img src={src} alt="" draggable={false} onError={() => setBroken(true)} />
    </span>
  );
}
