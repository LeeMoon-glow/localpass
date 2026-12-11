import { useEffect, useRef, useState } from 'react';
import {
  AddPassword,
  UpdatePassword,
  SelectAndReadImage,
  GetItemHistory,
  PreviewVersion,
  RestoreVersion,
} from '../../wailsjs/go/main/App';
import { core } from '../../wailsjs/go/models';
import { BrowserQRCodeReader } from '@zxing/browser';
import jsQR from 'jsqr';
import { Icon } from './icons';
import { Dialog, generatePassword, pwLabel, pwScore, useToast } from './ui';
import { VersionTimeline } from './HistoryBits';
import TOTPDisplay from './TOTPDisplay';
import { t as tr } from '../i18n';

type ItemType = 'password' | 'secure_note' | 'credit_card' | 'passkey';

const TYPES: Array<{ id: ItemType; label: string }> = [
  { id: 'password', label: tr("登录") },
  { id: 'passkey', label: tr("通行密钥") },
  { id: 'secure_note', label: tr("安全笔记") },
  { id: 'credit_card', label: tr("银行卡") },
];

export default function ItemDrawer({
  open,
  mode,
  item,
  onClose,
  onSaved,
}: {
  open: boolean;
  mode: 'create' | 'edit';
  item: core.PasswordItem | null;
  onClose: () => void;
  onSaved?: () => void;
}) {
  const toast = useToast();
  const [type, setType] = useState<ItemType>('password');
  const [title, setTitle] = useState('');
  const [username, setUsername] = useState('');
  const [password, setPassword] = useState('');
  const [url, setUrl] = useState('');
  const [notes, setNotes] = useState('');
  const [tags, setTags] = useState('');
  const [totpSecret, setTotpSecret] = useState('');
  const [showSecret, setShowSecret] = useState(false);
  const [showPw, setShowPw] = useState(false);
  const [passkey, setPasskey] = useState<core.PasskeyData | null>(null);
  const [saving, setSaving] = useState(false);

  const [history, setHistory] = useState<core.ItemVersion[]>([]);
  const [historyTotal, setHistoryTotal] = useState(0);
  const [historyLoading, setHistoryLoading] = useState(false);
  const [previewVer, setPreviewVer] = useState<number | null>(null);
  const [previewData, setPreviewData] = useState<core.PasswordItem | null>(null);
  const [previewLoadingVer, setPreviewLoadingVer] = useState<number | null>(null);
  const [showPreviewSecrets, setShowPreviewSecrets] = useState(false);
  const [restoreVer, setRestoreVer] = useState<number | null>(null);
  const [restoring, setRestoring] = useState(false);

  const titleRef = useRef<HTMLInputElement>(null);

  useEffect(() => {
    if (!open) return;
    const it = item;
    const raw = it?.type === 'login' ? 'password' : (it?.type as ItemType | undefined);
    setType(raw && TYPES.some((t) => t.id === raw) ? raw : 'password');
    setTitle(it?.title || '');
    setUsername(it?.username || '');
    setPassword(it?.password || '');
    setUrl(it?.url || '');
    setNotes(it?.notes || '');
    setTags((it?.tags || []).join(', '));
    setTotpSecret(it?.totpSecret || '');
    setPasskey(it?.passkey || null);
    setShowPw(false);
    setShowSecret(false);
    setHistory([]);
    setHistoryTotal(0);
    setPreviewVer(null);
    setPreviewData(null);
    setRestoreVer(null);

    if (mode === 'edit' && it?.id) {
      setHistoryLoading(true);
      GetItemHistory(it.id, 0, 100)
        .then((res) => {
          setHistory(res?.versions || []);
          setHistoryTotal(res?.total || 0);
        })
        .catch(() => {})
        .finally(() => setHistoryLoading(false));
    }

    window.setTimeout(() => titleRef.current?.focus(), 260);
  }, [open, mode, item]);

  useEffect(() => {
    if (!open) return;
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') onClose();
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, [open, onClose]);

  /* ------------------------------ 二维码扫码 ------------------------------ */

  const decodeDataURL = async (dataUrl: string) => {
    const img = new Image();
    img.src = dataUrl;
    await new Promise<void>((resolve, reject) => {
      img.onload = () => resolve();
      img.onerror = () => reject(new Error(tr("图片解码失败")));
    });

    let text = '';

    if ('BarcodeDetector' in window) {
      try {
        const Detector = (window as unknown as { BarcodeDetector: new (o: { formats: string[] }) => { detect: (img: HTMLImageElement) => Promise<Array<{ rawValue: string }>> } }).BarcodeDetector;
        const detector = new Detector({ formats: ['qr_code'] });
        const codes = await detector.detect(img);
        if (codes.length > 0) text = codes[0].rawValue;
      } catch { /* 继续尝试下一个引擎 */ }
    }

    if (!text) {
      try {
        const reader = new BrowserQRCodeReader();
        const res = await reader.decodeFromImageElement(img);
        text = res?.getText() || '';
      } catch { /* 继续 */ }
    }

    if (!text) {
      try {
        const canvas = document.createElement('canvas');
        canvas.width = img.width;
        canvas.height = img.height;
        const ctx = canvas.getContext('2d');
        if (ctx) {
          ctx.drawImage(img, 0, 0);
          const data = ctx.getImageData(0, 0, canvas.width, canvas.height);
          const qr = jsQR(data.data, data.width, data.height, { inversionAttempts: 'attemptBoth' });
          if (qr?.data) text = qr.data;
        }
      } catch { /* 忽略 */ }
    }

    if (!text) {
      toast(tr("未能在图片中识别到二维码，建议只截取二维码区域"), 'error');
      return;
    }
    if (text.startsWith('FIDO:/')) {
      toast(tr("这是 FIDO 跨设备登录码，不能作为 TOTP 密钥"), 'error');
      return;
    }

    let secret = '';
    try {
      const parsed = new URL(text);
      if (parsed.protocol === 'otpauth:') secret = parsed.searchParams.get('secret') || '';
    } catch { /* 非标准 URL */ }

    if (!secret) {
      const m = text.match(/[?&]secret=([A-Z2-7]+)/i);
      if (m?.[1]) secret = m[1];
      else {
        const clean = text.replace(/\s/g, '').toUpperCase();
        if (/^[A-Z2-7]+=*$/.test(clean) && clean.length >= 16) secret = clean;
      }
    }

    if (secret) {
      setTotpSecret(secret.toUpperCase());
      toast(tr("已从二维码提取 TOTP 密钥"), 'success');
    } else {
      toast(tr("该二维码不是有效的 TOTP 凭证"), 'error');
    }
  };

  const scanQR = async () => {
    try {
      const dataUrl = await SelectAndReadImage();
      if (dataUrl) await decodeDataURL(dataUrl);
    } catch {
      toast(tr("读取图片失败"), 'error');
    }
  };

  const onPaste = (e: React.ClipboardEvent) => {
    const items = e.clipboardData?.items;
    if (!items) return;
    for (let i = 0; i < items.length; i++) {
      if (items[i].type.includes('image')) {
        const file = items[i].getAsFile();
        if (file) {
          const reader = new FileReader();
          reader.onload = (ev) => {
            if (ev.target?.result) decodeDataURL(ev.target.result as string);
          };
          reader.readAsDataURL(file);
          e.preventDefault();
          return;
        }
      }
    }
  };

  /* ------------------------------ 历史版本 ------------------------------ */

  const previewVersion = async (ver: number) => {
    if (!item?.id) return;
    if (previewVer === ver) {
      setPreviewVer(null);
      setPreviewData(null);
      return;
    }
    setPreviewLoadingVer(ver);
    try {
      const data = await PreviewVersion(item.id, ver);
      setPreviewVer(ver);
      setPreviewData(data || null);
      setShowPreviewSecrets(false);
    } catch {
      toast(tr("预览失败"), 'error');
    } finally {
      setPreviewLoadingVer(null);
    }
  };

  const confirmRestore = async () => {
    if (restoreVer === null || !item?.id || restoring) return;
    setRestoring(true);
    try {
      await RestoreVersion(item.id, restoreVer);
      setRestoreVer(null);
      toast(tr('已恢复到版本 v{v}', { v: restoreVer }), 'success');
      onSaved?.();
      onClose();
    } catch (err) {
      toast(tr("恢复失败：") + String(err), 'error');
    } finally {
      setRestoring(false);
    }
  };

  /* ------------------------------ 保存 ------------------------------ */

  const submit = async (e: React.FormEvent) => {
    e.preventDefault();
    if (saving) return;
    if (!title.trim()) { toast(tr("请填写标题"), 'error'); titleRef.current?.focus(); return; }
    if (type === 'password' && !password) { toast(tr("登录条目需要填写密码"), 'error'); return; }

    const parsedTags = tags.split(',').map((t) => t.trim()).filter(Boolean);
    const payload = new core.PasswordItem({
      id: item?.id || crypto.randomUUID(),
      type,
      title: title.trim(),
      username,
      password,
      url,
      notes,
      isFavorite: item?.isFavorite || false,
      totpSecret,
      tags: parsedTags,
      passkey: passkey || undefined,
    });

    setSaving(true);
    try {
      if (mode === 'edit') {
        await UpdatePassword(payload);
        toast(tr("修改已保存"), 'success');
      } else {
        await AddPassword(payload);
        toast(tr("已保存到密码库"), 'success');
      }
      onSaved?.();
      onClose();
    } catch (err) {
      toast(tr("保存失败：") + String(err), 'error');
    } finally {
      setSaving(false);
    }
  };

  const score = pwScore(password);
  const scoreClass = score <= 1 ? 'weak' : score <= 3 ? 'mid' : 'strong';

  return (
    <>
      <div className={`scrim ${open ? 'open' : ''}`} onClick={onClose} />
      <aside
        className={`drawer ${open ? 'open' : ''}`}
        aria-hidden={!open}
        aria-label={mode === 'edit' ? tr("编辑项目") : tr("新建项目")}
      >
        <form onSubmit={submit} style={{ display: 'flex', flexDirection: 'column', height: '100%', minHeight: 0 }}>
          <div className="drawer-head">
            <h3>{mode === 'edit' ? tr("编辑项目") : tr("新建项目")}</h3>
            <button type="button" className="icon-btn" onClick={onClose} aria-label={tr("关闭")}>
              <Icon name="x" size={16} />
            </button>
          </div>

          <div className="drawer-body" onPaste={onPaste}>
            <div className="seg" role="tablist" aria-label={tr("条目类型")}>
              {TYPES.map((t) => (
                <button
                  key={t.id}
                  type="button"
                  className={type === t.id ? 'on' : ''}
                  disabled={mode === 'edit'}
                  onClick={() => setType(t.id)}
                >
                  {t.label}
                </button>
              ))}
            </div>

            <div className="form-row">
              <label htmlFor="f-title">{tr("标题")}</label>
              <input
                id="f-title"
                ref={titleRef}
                className="input"
                placeholder={tr("例如：GitHub")}
                value={title}
                onChange={(e) => setTitle(e.target.value)}
              />
            </div>

            {type !== 'secure_note' && (
              <div className="form-row">
                <label htmlFor="f-user">{type === 'credit_card' ? tr("持卡人") : tr("用户名 / 邮箱")}</label>
                <input
                  id="f-user"
                  className="input"
                  placeholder={type === 'credit_card' ? tr("例如：张三") : tr("例如：you@example.com")}
                  value={username}
                  onChange={(e) => setUsername(e.target.value)}
                />
              </div>
            )}

            {(type === 'password' || type === 'credit_card') && (
              <div className="form-row">
                <label htmlFor="f-pass">{type === 'credit_card' ? tr("卡号") : tr("密码")}</label>
                <div className="input-wrap">
                  <input
                    id="f-pass"
                    className="input"
                    type={showPw ? 'text' : 'password'}
                    placeholder={type === 'credit_card' ? tr("卡号") : tr("输入或生成一个强密码")}
                    value={password}
                    onChange={(e) => setPassword(e.target.value)}
                    autoComplete="off"
                  />
                  <div className="in-actions">
                    {type === 'password' && (
                      <button
                        type="button"
                        className="icon-btn sm"
                        title={tr("生成强密码")}
                        aria-label={tr("生成强密码")}
                        onClick={() => { setPassword(generatePassword()); setShowPw(true); }}
                      >
                        <Icon name="dice" size={14} />
                      </button>
                    )}
                    <button
                      type="button"
                      className="icon-btn sm"
                      title={showPw ? tr("隐藏") : tr("显示")}
                      aria-label={showPw ? tr("隐藏密码") : tr("显示密码")}
                      onClick={() => setShowPw((v) => !v)}
                    >
                      <Icon name={showPw ? 'eyeOff' : 'eye'} size={14} />
                    </button>
                  </div>
                </div>
                {type === 'password' && (
                  <>
                    {password && (
                      <div className="meter" aria-hidden="true">
                        {[0, 1, 2, 3].map((i) => (
                          <span key={i} className={i < score ? `on ${scoreClass}` : ''} />
                        ))}
                      </div>
                    )}
                    <div className="meter-label">{pwLabel(score, !password)}</div>
                  </>
                )}
              </div>
            )}

            {type === 'credit_card' && (
              <div style={{ display: 'grid', gridTemplateColumns: '1fr 1fr', gap: 10 }}>
                <div className="form-row">
                  <label htmlFor="f-exp">{tr("到期日")}</label>
                  <input id="f-exp" className="input" placeholder="MM/YY" value={url} onChange={(e) => setUrl(e.target.value)} />
                </div>
                <div className="form-row">
                  <label htmlFor="f-cvv">{tr("安全码")}</label>
                  <input id="f-cvv" className="input" placeholder="CVV" value={totpSecret} onChange={(e) => setTotpSecret(e.target.value)} />
                </div>
              </div>
            )}

            {(type === 'password' || type === 'passkey') && (
              <div className="form-row">
                <label htmlFor="f-url">{tr("网址")}</label>
                <input id="f-url" className="input" placeholder={tr("例如：https://github.com")} value={url} onChange={(e) => setUrl(e.target.value)} />
              </div>
            )}

            {type === 'password' && (
              <div className="form-row">
                <label htmlFor="f-totp">{tr("TOTP / 2FA 密钥")}</label>
                <div className="input-wrap">
                  <input
                    id="f-totp"
                    className="input"
                    type={showSecret ? 'text' : 'password'}
                    placeholder={tr("粘贴密钥，或扫描二维码")}
                    value={totpSecret}
                    onChange={(e) => setTotpSecret(e.target.value)}
                    autoComplete="off"
                  />
                  <div className="in-actions">
                    <button type="button" className="icon-btn sm" title={tr("显示密钥")} aria-label={tr("显示密钥")} onClick={() => setShowSecret((v) => !v)}>
                      <Icon name={showSecret ? 'eyeOff' : 'eye'} size={14} />
                    </button>
                    <button type="button" className="icon-btn sm" title={tr("从二维码图片导入")} aria-label={tr("从二维码图片导入")} onClick={scanQR}>
                      <Icon name="import" size={14} />
                    </button>
                  </div>
                </div>
                <div className="form-hint">{tr("支持粘贴二维码截图，或在任意位置按 ⌘V 直接粘贴图片。")}</div>
                {totpSecret && <TOTPDisplay secret={totpSecret} />}
              </div>
            )}

            {type === 'passkey' && (
              <div className="form-row">
                <label>{tr("通行密钥")}</label>
                <div className="alert alert-info" style={{ marginTop: 2 }}>
                  <Icon name="fingerprint" size={15} />
                  <div>
                    {passkey
                      ? <><b>{tr("已绑定")} {passkey.rpId}</b><span style={{ fontFamily: 'var(--mono)', fontSize: 11 }}>{passkey.credentialId?.slice(0, 20)}…</span></>
                      : <><b>{tr("尚未绑定通行密钥")}</b><span>{tr("在支持 WebAuthn 的网站注册时，LocalPass 会自动创建并保存。")}</span></>}
                  </div>
                </div>
              </div>
            )}

            <div className="form-row">
              <label htmlFor="f-notes">{tr("备注")}</label>
              <textarea
                id="f-notes"
                className="input"
                placeholder={tr("恢复码、安全问题等（仅本地加密存储）")}
                value={notes}
                onChange={(e) => setNotes(e.target.value)}
              />
            </div>

            <div className="form-row">
              <label htmlFor="f-tags">{tr("标签")}</label>
              <input id="f-tags" className="input" placeholder={tr("用逗号分隔，例如：工作, 开发")} value={tags} onChange={(e) => setTags(e.target.value)} />
            </div>

            {mode === 'edit' && (
              <VersionTimeline
                versions={history}
                total={historyTotal}
                loading={historyLoading}
                cb={{
                  previewVer,
                  previewData,
                  previewLoadingVer,
                  showSecrets: showPreviewSecrets,
                  onToggleSecrets: () => setShowPreviewSecrets((v) => !v),
                  onPreview: previewVersion,
                  onRestore: (v) => setRestoreVer(v),
                }}
              />
            )}
          </div>

          <div className="drawer-foot">
            <button type="button" className="btn btn-ghost" onClick={onClose}>{tr("取消")}</button>
            <button type="submit" className="btn btn-primary" disabled={saving || !title.trim()} title={!title.trim() ? tr("请先填写标题") : undefined}>
              {saving ? tr("保存中…") : mode === 'edit' ? tr("保存修改") : tr("保存项目")}
            </button>
          </div>
        </form>
      </aside>

      <Dialog
        open={restoreVer !== null}
        title={tr('恢复到版本 v{v}？', { v: restoreVer ?? '' })}
        description={tr("当前内容将被该版本覆盖，并记为一条新版本。历史不会被删除，可再次恢复。")}
        confirmText={tr("恢复")}
        busy={restoring}
        onCancel={() => setRestoreVer(null)}
        onConfirm={confirmRestore}
      />
    </>
  );
}
