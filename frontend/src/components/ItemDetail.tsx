import { useCallback, useEffect, useState } from 'react';
import { GetItemHistory, PreviewVersion } from '../../wailsjs/go/main/App';
import { core } from '../../wailsjs/go/models';
import { Icon } from './icons';
import { fmtDate, hostOf, pwScore, relativeTime, typeLabel } from './ui';
import { SnapshotRows, fieldLabel, maskValue } from './HistoryBits';
import Favicon from './Favicon';
import TOTPDisplay from './TOTPDisplay';
import { t as tr } from '../i18n';

function openExternal(url?: string) {
  if (!url) return;
  const target = url.includes('://') ? url : `https://${url}`;
  const w = window as unknown as { runtime?: { BrowserOpenURL?: (u: string) => void } };
  if (w.runtime?.BrowserOpenURL) w.runtime.BrowserOpenURL(target);
  else window.open(target, '_blank', 'noopener');
}

const HISTORY_PAGE = 6;

const SRC_LABEL: Record<string, string> = {
  ui: tr("界面修改"),
  extension: tr("浏览器扩展"),
  import: tr("导入"),
  sync: tr("云同步"),
  rollback: tr("版本回滚"),
  webauthn: tr("通行密钥"),
  migrate: tr("数据迁移"),
};

const STRENGTH = [tr("未设置"), tr("弱"), tr("一般"), tr("良好"), tr("强")];

/** 一条历史记录的摘要：改了什么 + 从哪来 */
function verSummary(h: core.ItemVersion): string {
  const src = h.src ? SRC_LABEL[h.src] || h.src : '';
  if (h.diffs && h.diffs.length > 0) {
    const names = h.diffs.map((d) => fieldLabel(d.f)).join('、');
    return src ? `${names} · ${src}` : names;
  }
  return src ? tr('创建基线 · {v}', { v: src }) : tr("创建基线");
}

export default function ItemDetail({
  item,
  deleted = false,
  hasTwin = false,
  weak = false,
  reused = false,
  reuseCount = 0,
  related = [],
  onEdit,
  onFavorite,
  onDelete,
  onRestore,
  onPurge,
  onCopy,
  onOpenItem,
  onCloseDetail,
  onRestoreVersion,
}: {
  item: core.PasswordItem;
  deleted?: boolean;
  /* 回收站中的这条，在「全部项目」里还有一条相同站点+账号的条目 */
  hasTwin?: boolean;
  weak?: boolean;
  reused?: boolean;
  reuseCount?: number;
  related?: core.PasswordItem[];
  onEdit: () => void;
  onFavorite: () => void;
  onDelete: () => void;
  onRestore: () => void;
  onPurge: () => void;
  onCopy: (text: string, label: string) => void;
  onOpenItem?: (id: string) => void;
  onCloseDetail: () => void;
  onRestoreVersion: (ver: number) => void;
}) {
  const [revealed, setRevealed] = useState(false);

  /* 历史版本 */
  const [history, setHistory] = useState<core.ItemVersion[]>([]);
  const [historyTotal, setHistoryTotal] = useState(0);
  const [historyLoading, setHistoryLoading] = useState(false);
  const [openVer, setOpenVer] = useState<number | null>(null);
  const [preview, setPreview] = useState<core.PasswordItem | null>(null);
  const [previewLoading, setPreviewLoading] = useState<number | null>(null);
  const [previewError, setPreviewError] = useState<number | null>(null);
  const [showSecrets, setShowSecrets] = useState(false);

  useEffect(() => { setRevealed(false); }, [item.id]);

  useEffect(() => {
    if (!revealed) return;
    const t = window.setTimeout(() => setRevealed(false), 12000);
    return () => clearTimeout(t);
  }, [revealed]);

  const loadHistory = useCallback(async (limit: number) => {
    if (deleted) { setHistory([]); setHistoryTotal(0); return; }
    setHistoryLoading(true);
    try {
      const r = await GetItemHistory(item.id, 0, limit);
      setHistory(r.versions || []);
      setHistoryTotal(r.total || 0);
    } catch {
      setHistory([]);
      setHistoryTotal(0);
    } finally {
      setHistoryLoading(false);
    }
  }, [item.id, deleted]);

  /* item.ver 变化（含恢复到旧版本）后重新拉取 */
  useEffect(() => {
    setOpenVer(null);
    setPreview(null);
    setPreviewError(null);
    loadHistory(HISTORY_PAGE);
  }, [loadHistory, item.ver]);

  const toggleVersion = async (v: number) => {
    if (openVer === v) {
      setOpenVer(null);
      setPreview(null);
      return;
    }
    setOpenVer(v);
    setPreview(null);
    setPreviewError(null);
    setPreviewLoading(v);
    try {
      const data = await PreviewVersion(item.id, v);
      setPreview(data);
    } catch {
      setPreviewError(v);
    } finally {
      setPreviewLoading(null);
    }
  };

  const type = item.type || 'password';
  /* 旧版本（v1）只记录被删除条目的 ID，迁移时只能生成一行占位记录。
     它没有任何数据可恢复，界面上不要给「恢复」，恢复出来也只会在全部项目里留个空条目。 */
  const isLegacyPhantom =
    item.title === '(已删除·旧版本无快照)' &&
    !item.url && !item.username && !item.password && !item.notes &&
    !item.totpSecret && !(item.tags && item.tags.length) && !item.passkey;
  /* 银行卡的 url 字段存的是有效期（如 09/28），不能当域名解析 */
  const host = type === 'credit_card' ? '' : hostOf(item.url);
  /* 登录型条目：副标题直接给账号，类型标签是冗余信息 */
  const isLoginType = type === 'password' || type === 'login' || type === 'passkey';

  const score = isLoginType && item.password ? pwScore(item.password) : -1;
  const pwUpdated = item.fieldTs?.['password'];

  const Field = ({
    label,
    value,
    mono,
    copyable = true,
    href,
  }: { label: string; value?: string; mono?: boolean; copyable?: boolean; href?: string }) => (
    <div className="field">
      <span className="field-label">{label}</span>
      <span className={`field-value ${mono ? 'mono' : ''}`}>
        {value ? (href
          ? <a href="#" onClick={(e) => { e.preventDefault(); openExternal(href); }}>{value}</a>
          : value) : '—'}
      </span>
      <span className="field-actions">
        {href && (
          <button className="icon-btn sm" title={tr("在浏览器中打开")} aria-label={tr("在浏览器中打开")} onClick={() => openExternal(href)}>
            <Icon name="external" size={13} />
          </button>
        )}
        {copyable && value && (
          <button className="icon-btn sm" title={tr('复制{v}', { v: label })} aria-label={tr('复制{v}', { v: label })} onClick={() => onCopy(value, label)}>
            <Icon name="copy" size={13} />
          </button>
        )}
      </span>
    </div>
  );

  return (
    <div className="detail-scroll">
      <div className="detail-head">
        <Favicon item={item} size={44} fontSize={17} />
        <div className="detail-title">
          <h2>{item.title || tr("(无标题)")}</h2>
          <div className="detail-sub">
            {!isLoginType && (
              <>
                <span>{typeLabel(type)}</span>
                {(item.username || host) && <span>·</span>}
              </>
            )}
            {item.username && <span className="detail-user">{item.username}</span>}
            {item.username && host && <span>·</span>}
            {host && (
              <a href="#" onClick={(e) => { e.preventDefault(); openExternal(item.url); }}>
                {host}
                <Icon name="external" size={11} />
              </a>
            )}
          </div>
        </div>
        <div className="detail-actions">
          {deleted ? (
            isLegacyPhantom ? (
              /* 旧版本删除记录留下的占位条目：没有任何数据可恢复，只给「彻底删除」 */
              <button className="btn btn-danger-soft btn-sm" onClick={onPurge}>{tr("彻底删除")}</button>
            ) : (
              <>
                <button className="btn btn-secondary btn-sm" onClick={onRestore}>{tr("恢复")}</button>
                <button className="btn btn-danger-soft btn-sm" onClick={onPurge}>{tr("彻底删除")}</button>
              </>
            )
          ) : (
            <>
              <button
                className="icon-btn"
                onClick={onFavorite}
                title={item.isFavorite ? tr("取消收藏") : tr("加入收藏")}
                aria-label={item.isFavorite ? tr("取消收藏") : tr("加入收藏")}
              >
                <Icon
                  name="star"
                  size={16}
                  style={item.isFavorite ? { fill: '#F5A524', stroke: '#F5A524' } : undefined}
                />
              </button>
              <button className="btn btn-secondary btn-sm" onClick={onEdit}>
                <Icon name="note" size={13} />{tr("编辑")}
              </button>
              <button className="icon-btn" onClick={onDelete} title={tr("删除")} aria-label={tr("删除")}>
                <Icon name="trash" size={15} />
              </button>
            </>
          )}
          <span className="vsep" aria-hidden="true" />
          <button
            className="icon-btn"
            onClick={onCloseDetail}
            title={tr("收起详情栏 (⌘I)")}
            aria-label={tr("收起详情栏")}
          >
            <Icon name="panelRightClose" size={16} />
          </button>
        </div>
      </div>

      {deleted && (
        <div className="section">
          <div className="alert alert-warn" style={{ marginBottom: 0 }}>
            <Icon name="alert" size={15} />
            <div>
              <b>{tr("此项目在回收站中")}</b>
              {isLegacyPhantom ? (
                <span>
                  {tr("这是旧版本删除记录留下的占位条目（旧格式只保存了 ID，没有内容）。 没有数据可以恢复，建议直接「彻底删除」清掉。")}
                </span>
              ) : (
                <span>{tr("删除于")} {fmtDate(item.deletedAt)}{tr("，恢复后会回到「全部项目」。")}</span>
              )}
              {hasTwin && (
                <span>
                  {tr("「全部项目」里还有一条相同站点与账号的条目——通常是删除后又被浏览器扩展自动保存回来的副本。 两条要分别处理：想彻底清掉，请先删除全部项目里的那条，再到这里「彻底删除」。")}
                </span>
              )}
            </div>
          </div>
        </div>
      )}

      {!deleted && weak && (
        <div className="section">
          <div className="alert alert-warn" style={{ marginBottom: 0 }}>
            <Icon name="alert" size={15} />
            <div>
              <b>{tr("这个密码存在风险")}</b>
              <span>{reused ? tr("与其它条目使用了相同密码，一处泄露会波及全部。") : tr("长度或复杂度不足，容易被暴力破解。")}</span>
            </div>
            <button className="btn btn-secondary btn-sm" onClick={onEdit}>{tr("更换")}</button>
          </div>
        </div>
      )}

      {type === 'secure_note' ? (
        <div className="section">
          <div className="section-label">{tr("笔记内容")}</div>
          <div className="notes">{item.notes || tr("暂无内容")}</div>
        </div>
      ) : type === 'credit_card' ? (
        <div className="section">
          <div className="section-label">{tr("卡片信息")}</div>
          <Field label={tr("持卡人")} value={item.username} />
          <Field label={tr("卡号")} value={item.password} mono />
          <Field label={tr("有效期")} value={item.url} mono />
          <Field label={tr("安全码")} value={item.totpSecret} mono />
        </div>
      ) : (
        <>
          <div className="section">
            <div className="section-label">{tr("登录信息")}</div>
            <Field label={tr("用户名")} value={item.username} />
            {item.password && (
              <div className="field">
                <span className="field-label">{tr("密码")}</span>
                <span className={`field-value mono ${revealed ? '' : 'masked'}`}>
                  {revealed ? item.password : '••••••••••••'}
                </span>
                <span className="field-actions">
                  <button
                    className="icon-btn sm"
                    title={revealed ? tr("隐藏密码") : tr("显示密码")}
                    aria-label={revealed ? tr("隐藏密码") : tr("显示密码")}
                    onClick={() => setRevealed((v) => !v)}
                  >
                    <Icon name={revealed ? 'eyeOff' : 'eye'} size={13} />
                  </button>
                  <button className="icon-btn sm" title={tr("复制密码")} aria-label={tr("复制密码")} onClick={() => onCopy(item.password || '', tr("密码"))}>
                    <Icon name="copy" size={13} />
                  </button>
                </span>
              </div>
            )}
            {item.url && <Field label={tr("网站")} value={item.url} href={item.url} />}
          </div>

          {item.totpSecret && (
            <div className="section">
              <div className="section-label">{tr("双重验证")}</div>
              <TOTPDisplay secret={item.totpSecret} itemId={item.id} />
            </div>
          )}

          {(item.passkey || type === 'passkey') && (
            <div className="section">
              <div className="section-label">{tr("通行密钥")}</div>
              <div className="field">
                <span className="field-label">{tr("已绑定")}</span>
                <span className="field-value" style={{ display: 'flex', alignItems: 'center', gap: 7, color: 'var(--success)' }}>
                  <Icon name="fingerprint" size={14} />
                  {item.passkey?.rpId || host || '—'}
                </span>
                {item.passkey?.credentialId && (
                  <span className="field-actions" style={{ opacity: 1 }}>
                    <span className="form-hint" style={{ fontFamily: 'var(--mono)' }}>
                      {item.passkey.credentialId.slice(0, 10)}…
                    </span>
                  </span>
                )}
              </div>
            </div>
          )}
        </>
      )}

      {/* 安全评估：只在登录型、未删除时出现 */}
      {!deleted && isLoginType && item.password && (
        <div className="section">
          <div className="section-label">{tr("安全评估")}</div>

          <div className="metric">
            <span className="metric-label">{tr("密码强度")}</span>
            <span className="metric-value">
              <span className={`pw-bar lv${Math.max(0, score)}`} aria-hidden="true">
                {[1, 2, 3, 4].map((i) => <i key={i} className={i <= score ? 'on' : ''} />)}
              </span>
              <b className={`pw-word lv${Math.max(0, score)}`}>{STRENGTH[Math.max(0, score)]}</b>
            </span>
          </div>

          <div className="metric">
            <span className="metric-label">{tr("重复使用")}</span>
            <span className="metric-value">
              {reuseCount > 1 ? (
                <>
                  <Icon name="alert" size={13} className="warn" />
                  <b className="tone-warn">{tr("与另外")} {reuseCount - 1} {tr("个条目相同")}</b>
                </>
              ) : (
                <>
                  <Icon name="check" size={13} />
                  <span>{tr("未发现重复")}</span>
                </>
              )}
            </span>
          </div>

          <div className="metric">
            <span className="metric-label">{tr("双重验证")}</span>
            <span className="metric-value">
              {item.totpSecret ? (
                <><Icon name="shieldCheck" size={13} /><b className="tone-ok">{tr("已开启 TOTP")}</b></>
              ) : item.passkey ? (
                <><Icon name="fingerprint" size={13} /><b className="tone-ok">{tr("已绑定通行密钥")}</b></>
              ) : (
                <><Icon name="info" size={13} /><span className="tone-mute">{tr("未开启")}</span></>
              )}
            </span>
          </div>

          <div className="metric">
            <span className="metric-label">{tr("上次改密")}</span>
            <span className="metric-value">
              <Icon name="clock" size={13} />
              <span>{pwUpdated ? `${fmtDate(pwUpdated)} · ${relativeTime(pwUpdated)}` : '—'}</span>
            </span>
          </div>
        </div>
      )}

      {/* 历史版本 */}
      {!deleted && (
        <div className="section">
          <div className="section-label">
            {tr("历史版本")}
            {historyTotal > 0 && <span className="section-count">{historyTotal}</span>}
          </div>

          {historyLoading && history.length === 0 ? (
            <div className="form-hint">{tr("加载历史中…")}</div>
          ) : history.length === 0 ? (
            <div className="form-hint">{tr("还没有历史记录，修改并保存后会在这里留档。")}</div>
          ) : (
            <>
              <ol className="vlist">
                {history.map((h) => {
                  const isCur = h.v === (item.ver || 1);
                  const open = openVer === h.v;
                  return (
                    <li key={h.vid || h.v} className={`vitem ${open ? 'open' : ''}`}>
                      <button className="vhead" onClick={() => toggleVersion(h.v)} aria-expanded={open}>
                        <span className={`vdot ${isCur ? 'cur' : ''}`} aria-hidden="true" />
                        <span className="vmain">
                          <span className="vtitle">
                            v{h.v}
                            {isCur && <em className="vbadge">{tr("当前")}</em>}
                            <span className="vtime">{relativeTime(h.ts) || fmtDate(h.ts)}</span>
                          </span>
                          <span className="vmeta">{verSummary(h)}</span>
                        </span>
                        <Icon name="chevronDown" size={14} className={`vchev ${open ? 'up' : ''}`} />
                      </button>

                      {open && (
                        <div className="vbody">
                          {h.diffs && h.diffs.length > 0 && (
                            <div className="vdiffs">
                              {h.diffs.map((d, di) => (
                                <div key={di} className="vdiff">
                                  <b>{fieldLabel(d.f)}</b>
                                  <span className="vd-old">{maskValue(d.f, d.o)}</span>
                                  <span className="vd-arrow">→</span>
                                  <span className="vd-new">{maskValue(d.f, d.n)}</span>
                                </div>
                              ))}
                            </div>
                          )}

                          {previewLoading === h.v ? (
                            <div className="form-hint">{tr("读取版本内容…")}</div>
                          ) : previewError === h.v ? (
                            <div className="form-hint">{tr("该版本内容读取失败。")}</div>
                          ) : preview && openVer === h.v ? (
                            <div className="snapshot">
                              <div className="snapshot-head">
                                <span className="form-hint" style={{ fontWeight: 600 }}>v{h.v} {tr("完整内容")}</span>
                                <button className="btn btn-ghost btn-sm" onClick={() => setShowSecrets((s) => !s)}>
                                  <Icon name={showSecrets ? 'eyeOff' : 'eye'} size={12} />
                                  {showSecrets ? tr("隐藏敏感值") : tr("显示敏感值")}
                                </button>
                              </div>
                              <SnapshotRows item={preview} revealed={showSecrets} />
                            </div>
                          ) : null}

                          {!isCur && (
                            <div className="vfoot">
                              <span className="form-hint">{tr("恢复后会生成新版本，历史不会丢失")}</span>
                              <button className="btn btn-secondary btn-sm" onClick={() => onRestoreVersion(h.v)}>
                                <Icon name="undo" size={12} />{tr("恢复到此版本")}
                              </button>
                            </div>
                          )}
                        </div>
                      )}
                    </li>
                  );
                })}
              </ol>

              {historyTotal > history.length && (
                <button
                  className="btn btn-ghost btn-sm vmore"
                  disabled={historyLoading}
                  onClick={() => loadHistory(history.length + 10)}
                >
                  {historyLoading ? tr("加载中…") : tr('查看更早的 {n} 个版本', { n: historyTotal - history.length })}
                </button>
              )}
            </>
          )}
        </div>
      )}

      {type !== 'secure_note' && item.notes && (
        <div className="section">
          <div className="section-label">{tr("备注")}</div>
          <div className="notes">{item.notes}</div>
        </div>
      )}

      {item.tags && item.tags.length > 0 && (
        <div className="section">
          <div className="section-label">{tr("标签")}</div>
          <div className="tag-row">
            {item.tags.map((t) => <span key={t} className="tag">{t}</span>)}
          </div>
        </div>
      )}

      {!deleted && related.length > 0 && (
        <div className="section">
          <div className="section-label">
            {tr("同一站点")}
            <span className="section-count">{related.length}</span>
          </div>
          <div className="rel-list">
            {related.map((r) => (
              <button key={r.id} className="rel-item" onClick={() => onOpenItem?.(r.id)}>
                <Favicon item={r} size={22} fontSize={10} />
                <span className="rel-main">
                  <span className="rel-title">{r.title || tr("(无标题)")}</span>
                  <span className="rel-sub">{r.username || typeLabel(r.type)}</span>
                </span>
                <Icon name="chevronRight" size={13} />
              </button>
            ))}
          </div>
        </div>
      )}

      <div className="section">
        <div className="meta-row">
          <span>{tr("创建于")} <b>{fmtDate(item.createdAt)}</b></span>
          <span>{tr("最近修改")} <b>{relativeTime(item.updatedAt) || fmtDate(item.updatedAt)}</b></span>
          <span>{tr("版本")} <b>v{item.ver || 1}</b></span>
          <span className="meta-id">
            ID <b className="mono">{item.id.slice(0, 8)}</b>
            <button
              className="icon-btn sm"
              title={tr("复制条目 ID")}
              aria-label={tr("复制条目 ID")}
              onClick={() => onCopy(item.id, tr("条目 ID"))}
            >
              <Icon name="copy" size={11} />
            </button>
          </span>
        </div>
      </div>
    </div>
  );
}
