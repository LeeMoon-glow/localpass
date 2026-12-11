import { createContext, useCallback, useContext, useEffect, useRef, useState, type ReactNode } from 'react';
import { Icon, type IconName } from './icons';
import { t as tr } from '../i18n';

/* ------------------------------- Toast ------------------------------- */

type ToastType = 'info' | 'success' | 'error';
type ToastFn = (msg: string, type?: ToastType) => void;

const ToastCtx = createContext<ToastFn>(() => {});
export const useToast = () => useContext(ToastCtx);

interface ToastItem { id: number; msg: string; type: ToastType }

export function ToastProvider({ children }: { children: ReactNode }) {
  const [items, setItems] = useState<ToastItem[]>([]);
  const seq = useRef(0);

  const push = useCallback<ToastFn>((msg, type = 'info') => {
    const id = ++seq.current;
    setItems((prev) => [...prev, { id, msg, type }]);
    window.setTimeout(() => setItems((prev) => prev.filter((t) => t.id !== id)), 2600);
  }, []);

  return (
    <ToastCtx.Provider value={push}>
      {children}
      <div className="toast-wrap" role="status" aria-live="polite">
        {items.map((t) => (
          <div key={t.id} className={`toast ${t.type === 'error' ? 'error' : ''}`}>
            <Icon name={t.type === 'error' ? 'alert' : 'check'} size={14} />
            <span>{t.msg}</span>
          </div>
        ))}
      </div>
    </ToastCtx.Provider>
  );
}

/* ------------------------------- Dialog ------------------------------- */

export function Dialog({
  open,
  title,
  description,
  confirmText = tr("确定"),
  cancelText = tr("取消"),
  danger = false,
  busy = false,
  onConfirm,
  onCancel,
  children,
}: {
  open: boolean;
  title: string;
  description?: ReactNode;
  confirmText?: string;
  cancelText?: string;
  danger?: boolean;
  busy?: boolean;
  onConfirm: () => void;
  onCancel: () => void;
  children?: ReactNode;
}) {
  useEffect(() => {
    if (!open) return;
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape' && !busy) onCancel();
      if (e.key === 'Enter' && !busy) onConfirm();
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, [open, busy, onCancel, onConfirm]);

  return (
    <div
      className={`modal-scrim ${open ? 'open' : ''}`}
      onClick={(e) => { if (e.target === e.currentTarget && !busy) onCancel(); }}
      aria-hidden={!open}
    >
      <div className="modal" role="dialog" aria-modal="true" aria-label={title}>
        <div className="modal-head">
          <h3>{title}</h3>
          {description && <p>{description}</p>}
        </div>
        {children && <div className="modal-body">{children}</div>}
        <div className="modal-foot">
          <button className="btn btn-secondary" onClick={onCancel} disabled={busy}>{cancelText}</button>
          <button
            className={`btn ${danger ? 'btn-danger' : 'btn-primary'}`}
            onClick={onConfirm}
            disabled={busy}
          >
            {busy ? tr("处理中…") : confirmText}
          </button>
        </div>
      </div>
    </div>
  );
}

/* ------------------------------- 基础展示件 ------------------------------- */

const PALETTE = ['#2563EB', '#0F7B55', '#9A5B08', '#7C3AED', '#C2410C', '#0891B2', '#BE123C', '#4B5563'];

const BRAND: Array<[RegExp, string]> = [
  [/github/i, '#4B5563'],
  [/google|gmail/i, '#4285F4'],
  [/figma/i, '#F24E1E'],
  [/notion/i, '#4B5563'],
  [/apple|icloud/i, '#4B5563'],
  [/支付宝|alipay/i, '#1677FF'],
  [/微信|wechat/i, '#07C160'],
  [/招商|cmb/i, '#C7000B'],
  [/阿里|aliyun/i, '#FF6A00'],
  [/京东|jd\.com/i, '#E1251B'],
  [/12306|铁路/i, '#1B4A9C'],
  [/steam/i, '#3D5A80'],
  [/netflix/i, '#E50914'],
  [/知乎|zhihu/i, '#0084FF'],
  [/dribbble/i, '#EA4C89'],
];

export function itemColor(item: { title?: string; url?: string }): string {
  const key = `${item.title || ''} ${item.url || ''}`;
  for (const [re, c] of BRAND) if (re.test(key)) return c;
  let h = 0;
  for (let i = 0; i < key.length; i++) h = (h * 31 + key.charCodeAt(i)) >>> 0;
  return PALETTE[h % PALETTE.length];
}

export function initial(item: { title?: string }): string {
  const t = (item.title || '').trim();
  if (!t) return '?';
  const cn = t.match(/[\u4e00-\u9fa5]/);
  if (cn) return cn[0];
  return t.slice(0, 1).toUpperCase();
}

export function avatarStyle(item: { title?: string; url?: string }) {
  const c = itemColor(item);
  return { background: `${c}24`, color: c } as const;
}

export function Avatar({ item, size = 30, fontSize }: { item: { title?: string; url?: string }; size?: number; fontSize?: number }) {
  return (
    <span
      className="avatar"
      style={{ ...avatarStyle(item), width: size, height: size, fontSize: fontSize ?? size * 0.42, borderRadius: size * 0.29 }}
    >
      {initial(item)}
    </span>
  );
}

export function Switch({
  checked,
  onChange,
  label,
  disabled,
}: {
  checked: boolean;
  onChange: (v: boolean) => void;
  label: string;
  disabled?: boolean;
}) {
  return (
    <label className="switch" style={disabled ? { opacity: .55, cursor: 'default' } : undefined}>
      <input
        type="checkbox"
        checked={checked}
        disabled={disabled}
        onChange={(e) => onChange(e.target.checked)}
      />
      <span className="track" />
      <span>{label}</span>
    </label>
  );
}

export function EmptyState({
  icon = 'shieldCheck',
  title,
  desc,
  action,
}: {
  icon?: IconName;
  title: string;
  desc?: string;
  action?: ReactNode;
}) {
  return (
    <div className="blocking">
      <div className="blocking-ico"><Icon name={icon} size={24} /></div>
      <h3>{title}</h3>
      {desc && <p>{desc}</p>}
      {action}
    </div>
  );
}

/* ------------------------------- 工具函数 ------------------------------- */

export function hostOf(url?: string): string {
  if (!url) return '';
  try {
    return new URL(url.includes('://') ? url : `https://${url}`).host.replace(/^www\./, '');
  } catch {
    return url.replace(/^https?:\/\//, '').replace(/\/.*$/, '');
  }
}

export const TYPE_LABEL: Record<string, string> = {
  password: tr("登录"),
  login: tr("登录"),
  passkey: tr("通行密钥"),
  secure_note: tr("安全笔记"),
  note: tr("安全笔记"),
  credit_card: tr("银行卡"),
  card: tr("银行卡"),
};

export function typeLabel(t?: string) {
  return TYPE_LABEL[t || 'password'] || tr("登录");
}

export function pwScore(p: string): number {
  if (!p) return 0;
  let s = 0;
  if (p.length >= 8) s++;
  if (p.length >= 12) s++;
  if (/[A-Z]/.test(p)) s++;
  if (/[0-9]/.test(p)) s++;
  if (/[^A-Za-z0-9]/.test(p)) s++;
  return Math.min(4, s);
}

/**
 * 只有「登录型」条目才存在真正的登录密码。
 * 安全笔记没有密码，银行卡的 password 字段存的是卡号，
 * 直接拿 pwScore(item.password) 判定会把它们误报成弱密码。
 */
export function hasLoginPassword(item: { type?: string; password?: string }): boolean {
  const t = item.type || 'password';
  return (t === 'password' || t === 'login' || t === 'passkey') && !!item.password;
}

/** 弱密码：仅针对登录型条目判定 */
export function isWeakPassword(item: { type?: string; password?: string }): boolean {
  return hasLoginPassword(item) && pwScore(item.password || '') <= 1;
}

export function pwLabel(score: number, empty: boolean): string {
  if (empty) return tr("建议 16 位以上，混合大小写、数字与符号");
  if (score <= 1) return tr("弱 · 容易被猜到");
  if (score <= 3) return tr("中等 · 建议再加长");
  return tr("强 · 很好");
}

export function generatePassword(len = 18): string {
  const chars = 'abcdefghijkmnopqrstuvwxyzABCDEFGHJKLMNPQRSTUVWXYZ23456789!@#$%^&*';
  const arr = new Uint32Array(len);
  crypto.getRandomValues(arr);
  let out = '';
  for (let i = 0; i < len; i++) out += chars[arr[i] % chars.length];
  return out;
}

export function fmtDate(ts?: number): string {
  if (!ts) return '—';
  try { return new Date(ts).toLocaleString(); } catch { return '—'; }
}

export function fmtDateShort(ts?: number): string {
  if (!ts) return '—';
  try { return new Date(ts).toLocaleDateString(); } catch { return '—'; }
}

export function relativeTime(ts?: number): string {
  if (!ts) return '';
  const diff = Date.now() - ts;
  const min = Math.floor(diff / 60000);
  if (min < 1) return tr("刚刚");
  if (min < 60) return tr('{n} 分钟前', { n: min });
  const h = Math.floor(min / 60);
  if (h < 24) return tr('{n} 小时前', { n: h });
  const d = Math.floor(h / 24);
  if (d < 30) return tr('{n} 天前', { n: d });
  return fmtDateShort(ts);
}
