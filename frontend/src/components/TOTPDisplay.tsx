import { useEffect, useRef, useState } from 'react';
import { GenerateTOTP, ClearClipboard } from '../../wailsjs/go/main/App';
import { Icon } from './icons';
import { useToast } from './ui';
import { t as tr } from '../i18n';

/**
 * 双重验证码：6 位码 + 30 秒倒计时环 + 一键复制（60 秒后清空剪贴板）。
 */
export default function TOTPDisplay({ secret }: { secret: string; itemId?: string }) {
  const [code, setCode] = useState('');
  const [remain, setRemain] = useState(30);
  const toast = useToast();
  const timer = useRef<number | null>(null);

  useEffect(() => {
    if (!secret) return;
    let cancelled = false;

    const fetchCode = async () => {
      try {
        const c = await GenerateTOTP(secret);
        if (!cancelled) setCode(c);
      } catch {
        if (!cancelled) setCode('');
      }
    };

    const tick = () => {
      const left = 30 - (Math.floor(Date.now() / 1000) % 30);
      setRemain(left);
      if (left === 30) fetchCode();
    };

    fetchCode();
    tick();
    timer.current = window.setInterval(tick, 1000);
    return () => {
      cancelled = true;
      if (timer.current) clearInterval(timer.current);
    };
  }, [secret]);

  if (!secret) return null;

  const pretty = code ? code.replace(/(\d{3})(\d{3})/, '$1 $2') : '••• •••';
  /* 弧长直接对应「剩余秒数」：越接近 0 弧越短，归零时重置 */
  const arc = (remain / 30) * 94.2;

  const copy = async () => {
    if (!code) return;
    try {
      await navigator.clipboard.writeText(code);
      toast(tr("已复制验证码 · 60 秒后自动清除"), 'success');
      window.setTimeout(() => { ClearClipboard(); }, 60000);
    } catch {
      toast(tr("复制失败，请检查剪贴板权限"), 'error');
    }
  };

  return (
    <div className={`totp ${remain <= 5 ? 'soon' : ''}`}>
      <div>
        <div className="totp-code">{pretty}</div>
        <div className="totp-cap">{tr('{n} 秒后刷新', { n: remain })}</div>
      </div>
      <div className="totp-right">
        <svg width="34" height="34" viewBox="0 0 36 36" style={{ transform: 'rotate(-90deg)' }} aria-hidden="true">
          <circle cx="18" cy="18" r="15" fill="none" stroke="var(--border-2)" strokeWidth="2.5" />
          <circle
            cx="18" cy="18" r="15" fill="none"
            stroke="var(--accent)" strokeWidth="2.5" strokeLinecap="round"
            style={{
              strokeDasharray: `${arc} 94.2`,
              transition: 'stroke-dasharray 900ms linear',
            }}
          />
        </svg>
        <button className="icon-btn" onClick={copy} title={tr("复制验证码")} aria-label={tr("复制验证码")}>
          <Icon name="copy" size={15} />
        </button>
      </div>
    </div>
  );
}
