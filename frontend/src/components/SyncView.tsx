import { useEffect, useState } from 'react';
import {
  GetSyncConfig,
  UpdateSyncConfig,
  GetRemoteFileInfo,
  DiagnoseSync,
  JoinCloudVault,
  CheckCloudVault,
  GetRemoteUserInfo,
  TriggerManualSync,
} from '../../wailsjs/go/main/App';
import { Icon } from './icons';
import { Dialog, useToast } from './ui';
import { t as tr } from '../i18n';

const PROVIDERS = [
  { id: 'webdav', name: 'WebDAV', desc: tr("坚果云 / Nextcloud / 群晖 NAS"), icon: 'globe' as const },
];

/** Wails 把 Go error 转成 "Error: xxx"，展示时去掉前缀 */
function errText(e: unknown): string {
  const raw = e instanceof Error ? e.message : String(e ?? '');
  return raw.replace(/^Error:\s*/, '').trim() || tr("未知错误");
}

export default function SyncView() {
  const toast = useToast();
  const [configs, setConfigs] = useState<Record<string, Record<string, string>>>({});
  const [mode, setMode] = useState<'main' | 'select' | 'config'>('main');
  const [editing, setEditing] = useState('');
  const [settings, setSettings] = useState<Record<string, string>>({});
  const [syncMode, setSyncMode] = useState('auto');
  const [remote, setRemote] = useState<Record<string, any>>({});
  const [remoteErr, setRemoteErr] = useState<Record<string, string>>({});
  const [diag, setDiag] = useState<Record<string, string>>({});
  const [joinOpen, setJoinOpen] = useState(false);
  const [joinSecret, setJoinSecret] = useState('');
  const [joinMode, setJoinMode] = useState<'merge' | 'replace'>('merge');
  const [joinBusy, setJoinBusy] = useState(false);
  const [joinInfo, setJoinInfo] = useState<string>('');
  const [users, setUsers] = useState<Record<string, string>>({});
  const [fetching, setFetching] = useState<Record<string, boolean>>({});
  const [saving, setSaving] = useState(false);
  const [syncing, setSyncing] = useState(false);
  const [removeTarget, setRemoveTarget] = useState<string | null>(null);

  const loadConfigs = () => {
    GetSyncConfig().then((c: any) => {
      const parsed = c || {};
      setConfigs(parsed);
      Object.keys(parsed).forEach(fetchRemote);
    }).catch(() => {});
  };

  useEffect(() => { loadConfigs(); }, []);

  const fetchRemote = async (pid: string) => {
    setFetching((p) => ({ ...p, [pid]: true }));
    try {
      const info = await GetRemoteFileInfo(pid);
      setRemote((p) => ({ ...p, [pid]: info }));
      setRemoteErr((p) => ({ ...p, [pid]: '' }));
      try {
        const u = await GetRemoteUserInfo(pid);
        setUsers((p) => ({ ...p, [pid]: u }));
      } catch {
        setUsers((p) => ({ ...p, [pid]: '' }));
      }
    } catch (err) {
      setRemote((p) => ({ ...p, [pid]: null }));
      setRemoteErr((p) => ({ ...p, [pid]: errText(err) }));
      return;
    } finally {
      setFetching((p) => ({ ...p, [pid]: false }));
    }
  };

  const startConfig = (pid: string) => {
    setEditing(pid);
    setSettings(configs[pid] || {});
    setSyncMode(configs[pid]?.syncMode || 'auto');
    setMode('config');
  };

  const save = async () => {
    setSaving(true);
    try {
      await UpdateSyncConfig(editing, { ...settings, syncMode });
      toast(tr("已连接云端并完成校验"), 'success');
      loadConfigs();
      setMode('main');
    } catch (err) {
      toast(tr("连接失败：") + errText(err), 'error');
    } finally {
      setSaving(false);
    }
  };

  const remove = async () => {
    if (!removeTarget) return;
    try {
      await UpdateSyncConfig(removeTarget, {});
      setRemoveTarget(null);
      toast(tr("已移除该云端存储"), 'success');
      loadConfigs();
    } catch (err) {
      toast(tr("移除失败：") + String(err), 'error');
    }
  };

  const syncNow = async () => {
    setSyncing(true);
    try {
      await TriggerManualSync();
      toast(tr("同步完成"), 'success');
      loadConfigs();
    } catch (err) {
      toast(tr("同步失败：") + errText(err), 'error');
    } finally {
      setSyncing(false);
    }
  };

  const configured = Object.keys(configs);

  if (mode === 'select') {
    return (
      <div className="page">
        <div className="page-inner">
          <div className="page-head">
            <div>
              <h1>{tr("选择云端存储")}</h1>
              <p className="page-desc">{tr("云端只保存加密后的密文，服务商无法读取内容。")}</p>
            </div>
            <div className="spacer" />
            <button className="btn btn-secondary btn-sm" onClick={() => setMode('main')}>{tr("返回")}</button>
          </div>
          {PROVIDERS.map((p) => (
            <button key={p.id} className="opt" onClick={() => startConfig(p.id)}>
              <span className="opt-ico"><Icon name={p.icon} size={16} /></span>
              <span><b>{p.name}</b><span>{p.desc}</span></span>
              <Icon name="external" size={14} />
            </button>
          ))}
        </div>
      </div>
    );
  }

  if (mode === 'config') {
    const provider = PROVIDERS.find((p) => p.id === editing);
    return (
      <div className="page">
        <div className="page-inner">
          <div className="page-head">
            <div>
              <h1>{provider?.name || tr("同步配置")}</h1>
              <p className="page-desc">{tr("填写 WebDAV 地址与凭据。坚果云用户请使用「应用密码」而非登录密码。")}</p>
            </div>
            <div className="spacer" />
            <button className="btn btn-secondary btn-sm" onClick={() => setMode('main')}>{tr("返回")}</button>
          </div>

          <section className="card">
            <div className="card-head">
              <div className="ico"><Icon name="cloud" size={15} /></div>
              <div>
                <h3>{tr("服务器信息")}</h3>
                <p>{provider?.desc}</p>
              </div>
            </div>

            <div className="form-row" style={{ marginBottom: 12 }}>
              <label htmlFor="s-endpoint">{tr("服务器地址")}</label>
              <input
                id="s-endpoint"
                className="input"
                placeholder="https://dav.jianguoyun.com/dav/"
                value={settings.endpoint || ''}
                onChange={(e) => setSettings({ ...settings, endpoint: e.target.value })}
              />
              <div style={{ marginTop: 4, fontSize: 12, opacity: 0.65 }}>
                {tr("坚果云填")} <code>https://dav.jianguoyun.com/dav/</code> {tr("即可：根目录可读不可写， 会自动写进同级的")} <code>LocalPass/</code> {tr("文件夹（不存在则自动创建）。")}
              </div>
            </div>
            <div className="form-row" style={{ marginBottom: 12 }}>
              <label htmlFor="s-user">{tr("用户名")}</label>
              <input
                id="s-user"
                className="input"
                placeholder={tr("邮箱账号")}
                value={settings.username || ''}
                onChange={(e) => setSettings({ ...settings, username: e.target.value })}
              />
            </div>
            <div className="form-row" style={{ marginBottom: 12 }}>
              <label htmlFor="s-pass">{tr("密码")}</label>
              <input
                id="s-pass"
                className="input"
                type="password"
                placeholder={tr("应用密码")}
                value={settings.password || ''}
                onChange={(e) => setSettings({ ...settings, password: e.target.value })}
              />
            </div>
            <div className="form-row">
              <label htmlFor="s-mode">{tr("触发机制")}</label>
              <select id="s-mode" className="input" value={syncMode} onChange={(e) => setSyncMode(e.target.value)}>
                <option value="auto">{tr("自动（修改后推送，启动时拉取）")}</option>
                <option value="manual">{tr("手动（仅在点击同步时执行）")}</option>
              </select>
            </div>

            <div className="alert alert-info" style={{ marginTop: 14 }}>
              <Icon name="info" size={14} />
              <div>{tr("多端冲突采用字段级合并：密码、TOTP 各取最新，历史与操作日志取并集，删除墓碑只在确认晚于对方改动时生效。")}</div>
            </div>

            <div className="card-actions">
              <button className="btn btn-primary btn-sm" onClick={save} disabled={saving}>
                {saving ? tr("保存中…") : tr("保存并连接")}
              </button>
              <button className="btn btn-ghost btn-sm" onClick={() => setMode('main')}>{tr("取消")}</button>
            </div>
          </section>
        </div>
      </div>
    );
  }

  return (
    <div className="page">
      <div className="page-inner">
        <div className="page-head">
          <div>
            <h1>{tr("云端同步")}</h1>
            <p className="page-desc">{tr("多设备通过 WebDAV 交换加密密文；主密码与明文都不会离开本机。")}</p>
          </div>
          <div className="spacer" />
          <button
            className="btn btn-ghost btn-sm"
            onClick={async () => {
              const pid = configured[0];
              if (!pid) { toast(tr("请先配置云端同步"), 'error'); return; }
              setJoinSecret('');
              setJoinMode('merge');
              setJoinInfo(tr("正在读取云端文件头…"));
              setJoinOpen(true);
              try {
                const info = await CheckCloudVault(pid);
                if (!info.exists) {
                  setJoinInfo(tr("云端还没有密码库文件，直接点「立即同步」即可上传本机这份。"));
                } else if (info.sameVault) {
                  setJoinInfo(tr("云端就是当前这份密码库，无需接入，直接同步即可。"));
                } else {
                  setJoinInfo(
                    tr('云端是另一份密码库（{fmt}，{size} KB）。', {
                      fmt: info.format === 'v2' ? tr('标识 {v}', { v: String(info.vaultId).slice(0, 8) }) : tr('旧格式'),
                      size: (info.size / 1024).toFixed(1),
                    }) +
                    (info.hasRecovery ? tr("可以用它的主密码或恢复码接入。") : tr("需要它的主密码才能接入。")),
                  );
                }
              } catch (e) {
                setJoinInfo(tr("读取云端信息失败：") + errText(e));
              }
            }}
          >
            <Icon name="database" size={13} />{tr("接入云端库")}
          </button>
          <button className="btn btn-secondary btn-sm" onClick={syncNow} disabled={syncing}>
            <Icon name="refresh" size={13} />{syncing ? tr("同步中…") : tr("立即同步")}
          </button>
        </div>

        {configured.length === 0 ? (
          <section className="card">
            <div className="blocking" style={{ height: 'auto', padding: '32px 16px' }}>
              <div className="blocking-ico"><Icon name="cloud" size={24} /></div>
              <h3>{tr("尚未配置云端同步")}</h3>
              <p>{tr("密码库目前只保存在这台设备上。添加 WebDAV 后可在多台设备间同步，云端只拿到密文。")}</p>
              <button className="btn btn-primary" onClick={() => setMode('select')}>
                <Icon name="plus" size={14} />{tr("添加云端存储")}
              </button>
            </div>
          </section>
        ) : (
          <>
            {configured.map((pid) => {
              const p = PROVIDERS.find((x) => x.id === pid);
              const info = remote[pid];
              const user = users[pid];
              return (
                <section key={pid} className="card">
                  <div className="card-head">
                    <div className="ico"><Icon name="globe" size={15} /></div>
                    <div style={{ flex: 1 }}>
                      <h3>{p?.name || pid}</h3>
                      <p>
                        {user
                          ? <span style={{ color: 'var(--success)' }}>{tr("已连接 ·")} {user}</span>
                          : fetching[pid] ? tr("正在查询云端…") : tr("已配置")}
                      </p>
                    </div>
                    <div style={{ display: 'flex', gap: 6 }}>
                      <button className="btn btn-secondary btn-sm" onClick={() => startConfig(pid)}>{tr("修改")}</button>
                      <button className="btn btn-ghost btn-sm" onClick={() => setRemoveTarget(pid)}>{tr("移除")}</button>
                    </div>
                  </div>

                  {fetching[pid] ? (
                    <div className="form-hint">{tr("正在查询云端文件…")}</div>
                  ) : info ? (
                    <>
                      <div className="kv">
                        <span className="kv-label">{tr("云端文件大小")}</span>
                        <span className="kv-value">{(info.size / 1024).toFixed(2)} KB</span>
                      </div>
                      <div className="kv">
                        <span className="kv-label">{tr("最后更新")}</span>
                        <span className="kv-value">{new Date(info.lastModified).toLocaleString()}</span>
                      </div>
                      {info.webUrl && (
                        <div className="card-actions">
                          <button className="btn btn-secondary btn-sm" onClick={() => window.open(info.webUrl, '_blank')}>
                            <Icon name="external" size={13} />{tr("在浏览器中打开网盘")}
                          </button>
                          <button className="btn btn-ghost btn-sm" onClick={() => fetchRemote(pid)}>
                            <Icon name="refresh" size={13} />{tr("刷新状态")}
                          </button>
                        </div>
                      )}
                    </>
                  ) : (
                    (() => {
                      const msg = remoteErr[pid] || '';
                      const notFound = /不存在|为空|not found/i.test(msg);
                      // 403 是「服务端认得你但拒绝这次操作」，和 401 凭据错误要分开说
                      const forbidden = /403|被拒绝|限流/i.test(msg);
                      const authFail = !forbidden && /认证|401|应用密码/i.test(msg);
                      return (
                        <div className={`alert ${notFound ? 'alert-info' : 'alert-warn'}`}>
                          <Icon name={notFound ? 'info' : 'alert'} size={14} />
                          <div>
                            {notFound && (
                              <>
                                <b>{tr("云端还没有密码库文件")}</b>
                                <div style={{ marginTop: 4 }}>
                                  {tr("首次配置会自动上传一次；如果这里是空的，点右上角「立即同步」再试。 坚果云请填")} <code>https://dav.jianguoyun.com/dav/</code>{tr("，文件会写到 同级的")} <code>LocalPass/</code> {tr("下。")}
                                </div>
                              </>
                            )}
                            {authFail && !notFound && (
                              <>
                                <b>{tr("云端认证失败")}</b>
                                <div style={{ marginTop: 4 }}>
                                  {tr("坚果云需要用「应用密码」而不是登录密码： 坚果云网页 → 右上角账户 → 安全选项 → 添加应用 → 生成应用密码。")}
                                </div>
                              </>
                            )}
                            {forbidden && !notFound && (
                              <>
                                <b>{tr("云端拒绝访问（HTTP 403）")}</b>
                                <div style={{ marginTop: 4 }}>
                                  {tr("凭据通常没问题，问题在路径或频率：① 坚果云的")} <code>/dav/</code>
                                  {tr("根目录可读不可写，应让地址以")} <code>/dav/LocalPass/</code> {tr("这类子目录结尾； ② 坚果云对 WebDAV 有频率限制，短时间反复操作会被临时拒绝，等 1~2 分钟再试； ③ 若地址里带了子目录，确认应用密码对该目录有写权限。")}
                                </div>
                              </>
                            )}
                            {!notFound && !authFail && !forbidden && (
                              <>
                                <b>{tr("未能读取云端文件")}</b>
                                <div style={{ marginTop: 4 }}>{msg || tr("请检查网络与 WebDAV 配置。")}</div>
                              </>
                            )}
                            <div style={{ display: 'flex', gap: 8, marginTop: 10 }}>
                              <button
                                className="btn btn-secondary btn-sm"
                                onClick={() => fetchRemote(pid)}
                                disabled={fetching[pid]}
                              >
                                <Icon name="refresh" size={12} />{fetching[pid] ? tr("检测中…") : tr("重新检测")}
                              </button>
                              <button
                                className="btn btn-ghost btn-sm"
                                onClick={async () => {
                                  try {
                                    const report = await DiagnoseSync(pid);
                                    setDiag((p) => ({ ...p, [pid]: report }));
                                  } catch (e) {
                                    toast(tr("诊断失败：") + errText(e), 'error');
                                  }
                                }}
                              >
                                <Icon name="info" size={12} />{tr("诊断连接")}
                              </button>
                            </div>
                            {diag[pid] && (
                              <pre
                                style={{
                                  marginTop: 10,
                                  padding: 10,
                                  borderRadius: 8,
                                  background: 'var(--bg-sunken, rgba(0,0,0,.04))',
                                  fontSize: 12,
                                  lineHeight: 1.6,
                                  whiteSpace: 'pre-wrap',
                                  wordBreak: 'break-all',
                                }}
                              >
                                {diag[pid]}
                              </pre>
                            )}
                          </div>
                        </div>
                      );
                    })()
                  )}
                </section>
              );
            })}

            <button className="btn btn-secondary btn-sm" style={{ marginTop: 12 }} onClick={() => setMode('select')}>
              <Icon name="plus" size={13} />{tr("添加新的云端")}
            </button>
          </>
        )}
      </div>

      <Dialog
        open={!!removeTarget}
        title={tr("移除云端同步？")}
        description={tr("只会删除本机保存的同步配置，云端已有的加密备份不会被删除。")}
        confirmText={tr("移除")}
        danger
        onCancel={() => setRemoveTarget(null)}
        onConfirm={remove}
      />

      <Dialog
        open={joinOpen}
        title={tr("接入云端已有的密码库")}
        confirmText={joinBusy ? tr("接入中…") : tr("开始接入")}
        busy={joinBusy}
        onCancel={() => setJoinOpen(false)}
        onConfirm={async () => {
          const pid = configured[0];
          if (!pid) return;
          if (!joinSecret.trim()) { toast(tr("请输入云端库的主密码或恢复码"), 'error'); return; }
          setJoinBusy(true);
          try {
            await JoinCloudVault(pid, joinSecret.trim(), joinMode);
            toast(joinMode === 'merge' ? tr("已接入并合并，两边数据都保留") : tr("已切换到云端那份密码库"), 'success');
            setJoinOpen(false);
            setJoinSecret('');
            loadConfigs();
            window.setTimeout(() => window.location.reload(), 600);
          } catch (e) {
            toast(tr("接入失败：") + errText(e), 'error');
          } finally {
            setJoinBusy(false);
          }
        }}
      >
        <div className="dialog-body">
          <div className="alert alert-info" style={{ marginBottom: 12 }}>
            <Icon name="info" size={14} />
            <div>{joinInfo}</div>
          </div>
          <label className="field-label">{tr("云端库的主密码或恢复码")}</label>
          <input
            className="input"
            type="password"
            value={joinSecret}
            onChange={(e) => setJoinSecret(e.target.value)}
            placeholder={tr("两台设备用的是同一个主密码时，填同一个即可")}
            autoComplete="off"
          />
          <div style={{ marginTop: 12, fontSize: 13 }}>
            <label style={{ display: 'flex', gap: 8, alignItems: 'center', marginBottom: 6 }}>
              <input type="radio" checked={joinMode === 'merge'} onChange={() => setJoinMode('merge')} />
              {tr("合并（推荐）：两边条目都保留，冲突按字段取新")}
            </label>
            <label style={{ display: 'flex', gap: 8, alignItems: 'center' }}>
              <input type="radio" checked={joinMode === 'replace'} onChange={() => setJoinMode('replace')} />
              {tr("以云端为准：丢弃本机现有条目")}
            </label>
          </div>
          <p style={{ marginTop: 12, fontSize: 12, opacity: 0.7 }}>
            {tr("接入前会自动备份本机密码库；接入后两台设备就是同一份库，可以正常双向同步。")}
          </p>
        </div>
      </Dialog>
    </div>
  );
}
