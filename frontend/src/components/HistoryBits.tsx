import { core } from '../../wailsjs/go/models';
import { Icon } from './icons';
import { t as tr } from '../i18n';

// 历史版本时间线 / 快照预览共享组件（编辑抽屉 + 回收站共用）。

export function fieldLabel(f: string): string {
  const m: Record<string, string> = {
    password: tr("密码"), totpSecret: tr("TOTP密钥"), username: tr("账号"), url: tr("网址"),
    title: tr("标题"), notes: tr("备注"), isFavorite: tr("收藏"), tags: tr("标签"), type: tr("类型"), passkey: tr("通行密钥"),
  };
  return m[f] || f;
}

export function maskValue(f: string, v?: string): string {
  if (v === undefined || v === null) return tr("（空）");
  if (f === 'password' || f === 'totpSecret') {
    if (!v) return tr("（空）");
    return v.length <= 4 ? '****' : v.substring(0, 2) + '****' + v.substring(v.length - 2);
  }
  return v === '' ? tr("（空）") : (v.length > 40 ? v.substring(0, 40) + '…' : v);
}

function SnapRow({ label, value, sensitive, revealed }: {
  label: string; value?: string; sensitive: boolean; revealed: boolean;
}) {
  const display = !value ? tr("（空）") : (sensitive && !revealed ? '••••••••' : value);
  return (
    <div className="snap-row">
      <span className="k">{label}</span>
      <span className="v">{display}</span>
    </div>
  );
}

export function SnapshotRows({ item, revealed }: { item: core.PasswordItem; revealed: boolean }) {
  return (
    <>
      <SnapRow label={tr("标题")} value={item.title} sensitive={false} revealed={revealed} />
      <SnapRow label={tr("账号")} value={item.username} sensitive={false} revealed={revealed} />
      <SnapRow label={tr("密码")} value={item.password} sensitive revealed={revealed} />
      <SnapRow label={tr("网址")} value={item.url} sensitive={false} revealed={revealed} />
      <SnapRow label="TOTP" value={item.totpSecret} sensitive revealed={revealed} />
      <SnapRow label={tr("备注")} value={item.notes} sensitive={false} revealed={revealed} />
      <SnapRow label={tr("标签")} value={(item.tags || []).join(', ')} sensitive={false} revealed={revealed} />
      <SnapRow label={tr("收藏")} value={item.isFavorite ? tr('是') : tr('否')} sensitive={false} revealed={revealed} />
      {item.passkey && (
        <SnapRow
          label="Passkey"
          value={`${item.passkey.rpId} (${item.passkey.credentialId?.substring(0, 12)}…)`}
          sensitive
          revealed={revealed}
        />
      )}
    </>
  );
}

export interface TimelineCallbacks {
  previewVer: number | null;
  previewData: core.PasswordItem | null;
  previewLoadingVer: number | null;
  showSecrets: boolean;
  onToggleSecrets: () => void;
  onPreview: (ver: number) => void;
  onRestore: (ver: number) => void;
  restoreLabel?: string;
}

export function VersionTimeline({ versions, total, loading, cb }: {
  versions: core.ItemVersion[];
  total: number;
  loading: boolean;
  cb: TimelineCallbacks;
}) {
  if (!loading && versions.length === 0) return null;

  return (
    <div className="history">
      <h4>{tr("修改历史（")}{total || versions.length}）</h4>
      {loading && versions.length === 0 ? (
        <div className="form-hint">{tr("加载历史中…")}</div>
      ) : (
        <ul>
          {versions.map((h) => (
            <li key={h.vid || h.v}>
              <div className="h-row">
                <span className="h-v">v{h.v}</span>
                <span className="h-ts">
                  {new Date(h.ts).toLocaleString()}
                  {h.src ? ` · ${h.src}` : ''}
                  {h.note ? ` · ${h.note}` : ''}
                </span>
              </div>

              {h.diffs && h.diffs.length > 0 ? (
                h.diffs.map((d, di) => (
                  <div key={di} className="diff">
                    <b>{fieldLabel(d.f)}</b>：{maskValue(d.f, d.o)} → <code>{maskValue(d.f, d.n)}</code>
                  </div>
                ))
              ) : (
                <div className="diff" style={{ opacity: .7 }}>{h.note || tr("创建基线")}</div>
              )}

              <div className="h-actions">
                <button type="button" className="btn btn-secondary btn-sm" onClick={() => cb.onPreview(h.v)}>
                  {cb.previewLoadingVer === h.v ? tr("加载中…") : (cb.previewVer === h.v ? tr("收起预览") : tr("预览内容"))}
                </button>
                <button type="button" className="btn btn-ghost btn-sm" onClick={() => cb.onRestore(h.v)}>
                  {cb.restoreLabel || tr("恢复到此版本")}
                </button>
              </div>

              {cb.previewVer === h.v && cb.previewData && (
                <div className="snapshot">
                  <div className="snapshot-head">
                    <span style={{ fontSize: 12, fontWeight: 650 }}>v{h.v} {tr("完整内容")}</span>
                    <button type="button" className="btn btn-ghost btn-sm" onClick={cb.onToggleSecrets}>
                      <Icon name={cb.showSecrets ? 'eyeOff' : 'eye'} size={13} />
                      {cb.showSecrets ? tr("隐藏敏感值") : tr("显示敏感值")}
                    </button>
                  </div>
                  <SnapshotRows item={cb.previewData} revealed={cb.showSecrets} />
                </div>
              )}
            </li>
          ))}
        </ul>
      )}
    </div>
  );
}
