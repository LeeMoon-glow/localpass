import { useEffect, useState } from 'react';
import {
  GetVaultInfo,
  RevealInFinder,
  Lock,
  GetAutoLockMinutes,
  SetAutoLockMinutes,
  ExportCSV,
  IsBiometricSupported,
  GetEnableBiometrics,
  SetEnableBiometrics,
  GetEnableAuditLog,
  SetEnableAuditLog,
  SelectVaultDirectory,
  SetVaultPath,
  ClearFaviconCache,
  GetServiceStatus,
  GetKeepInBackground,
  SetKeepInBackground,
  GetAutoStart,
  SetAutoStart,
  EnterServiceMode,
  ExitServiceMode,
  QuitApp,
  GetVaultSecurityInfo,
  ChangeMasterPassword,
  GenerateRecoveryCode,
  RemoveRecoveryCode,
} from '../../wailsjs/go/main/App';
import type { main } from '../../wailsjs/go/models';
import { Icon } from './icons';
import { Dialog, Switch, useToast } from './ui';
import UpdateCard from './UpdateCard';
import { faviconEnabled, refreshFavicons, setFaviconEnabled } from './Favicon';
import { t as tr, LangToggle } from '../i18n';

interface VaultInfo {
  path: string;
  sizeBytes: number;
  sizeHuman: string;
  exists: boolean;
}

/** 后台服务运行时长：秒 → 人类可读 */
function humanDuration(seconds: number): string {
  if (!seconds || seconds < 60) return tr('{n} 秒', { n: Math.max(0, Math.round(seconds)) });
  if (seconds < 3600) return tr('{m} 分 {s} 秒', { m: Math.floor(seconds / 60), s: Math.round(seconds) % 60 });
  return tr('{h} 小时 {m} 分', { h: Math.floor(seconds / 3600), m: Math.floor(seconds / 60) % 60 });
}

export default function SettingsView({ onNavigate }: { onNavigate: (v: string) => void }) {
  const toast = useToast();
  const [info, setInfo] = useState<VaultInfo | null>(null);
  const [autoLock, setAutoLock] = useState(5);
  const [bioSupported, setBioSupported] = useState(false);
  const [bioEnabled, setBioEnabled] = useState(false);
  const [auditEnabled, setAuditEnabled] = useState(false);
  const [faviconsOn, setFaviconsOn] = useState(() => faviconEnabled());

  const [exportOpen, setExportOpen] = useState(false);
  const [exportPw, setExportPw] = useState('');
  const [exporting, setExporting] = useState(false);

  const [moveOpen, setMoveOpen] = useState(false);
  const [newDir, setNewDir] = useState('');
  const [moving, setMoving] = useState(false);

  const [svc, setSvc] = useState<main.ServiceStatus | null>(null);
  const [resident, setResident] = useState(true);
  const [autoStart, setAutoStartOn] = useState(false);
  const [quitOpen, setQuitOpen] = useState(false);
  const [enterSvcOpen, setEnterSvcOpen] = useState(false);
  const [exitSvcOpen, setExitSvcOpen] = useState(false);
  const [svcBusy, setSvcBusy] = useState(false);
  const [sec, setSec] = useState<main.VaultSecurityInfo | null>(null);
  const [pwOpen, setPwOpen] = useState(false);
  const [oldPw, setOldPw] = useState('');
  const [newPw, setNewPw] = useState('');
  const [newPw2, setNewPw2] = useState('');
  const [pwBusy, setPwBusy] = useState(false);
  const [codeOpen, setCodeOpen] = useState(false);
  const [recoveryCode, setRecoveryCode] = useState('');
  const [recRemoveOpen, setRecRemoveOpen] = useState(false);
  const [recBusy, setRecBusy] = useState(false);

  /* 后台服务状态是实时量（进程在别处跑、扩展在发请求），页面停留期间轮询刷新 */
  useEffect(() => {
    let alive = true;
    const tick = () => {
      GetServiceStatus()
        .then((s) => { if (alive) setSvc(s); })
        .catch(() => {});
    };
    tick();
    const timer = window.setInterval(tick, 5000);
    return () => { alive = false; window.clearInterval(timer); };
  }, []);

  useEffect(() => {
    GetKeepInBackground().then(setResident).catch(() => {});
    GetAutoStart().then(setAutoStartOn).catch(() => {});
    GetVaultSecurityInfo().then((v) => setSec(v as main.VaultSecurityInfo)).catch(() => {});
  }, []);

  useEffect(() => {
    GetVaultInfo().then((v) => setInfo(v as VaultInfo)).catch(() => {});
    GetAutoLockMinutes().then(setAutoLock).catch(() => {});
    GetEnableAuditLog().then(setAuditEnabled).catch(() => {});
    IsBiometricSupported().then((ok) => {
      setBioSupported(ok);
      if (ok) GetEnableBiometrics().then(setBioEnabled).catch(() => {});
    }).catch(() => {});
  }, []);

  const lockNow = async () => {
    await Lock();
    window.location.reload();
  };

  const copyPath = async () => {
    if (!info) return;
    await navigator.clipboard.writeText(info.path);
    toast(tr("路径已复制"), 'success');
  };

  const chooseDir = async () => {
    try {
      const dir = await SelectVaultDirectory();
      if (dir) { setNewDir(dir); setMoveOpen(true); }
    } catch (err) {
      toast(tr("选择目录失败：") + String(err), 'error');
    }
  };

  const applyMove = async (moveData: boolean) => {
    if (!newDir || moving) return;
    setMoving(true);
    try {
      await SetVaultPath(newDir, moveData);
      const v = await GetVaultInfo();
      setInfo(v as VaultInfo);
      setMoveOpen(false);
      toast(moveData ? tr("密码库已移动") : tr("已复制到新位置"), 'success');
    } catch (err) {
      toast(tr("更改存储位置失败：") + String(err), 'error');
    } finally {
      setMoving(false);
    }
  };

  const doExport = async () => {
    if (!exportPw) { toast(tr("请输入主密码"), 'error'); return; }
    setExporting(true);
    try {
      const csv = await ExportCSV(exportPw);
      const blob = new Blob([csv], { type: 'text/csv;charset=utf-8;' });
      const url = URL.createObjectURL(blob);
      const a = document.createElement('a');
      a.href = url;
      a.download = 'localpass_export.csv';
      document.body.appendChild(a);
      a.click();
      a.remove();
      URL.revokeObjectURL(url);
      setExportOpen(false);
      setExportPw('');
      toast(tr("已导出 CSV，请妥善保管"), 'success');
    } catch (err) {
      toast(tr("导出失败：") + String(err), 'error');
    } finally {
      setExporting(false);
    }
  };

  /* 本地接口可能由后台进程提供：界面自己的 server 没起，也不算「未启动」 */
  const listening = !!svc && (svc.running || svc.servicePid > 0);

  return (
    <div className="page">
      <div className="page-inner">
        <div className="page-head">
          <div>
            <h1>{tr("设置")}</h1>
            <p className="page-desc">{tr("密码库位置、解锁策略与数据导出。")}</p>
          </div>
        </div>

        {/* 存储位置 */}
        <section className="card">
          <div className="card-head">
            <div className="ico"><Icon name="database" size={15} /></div>
            <div>
              <h3>{tr("密码库存储")}</h3>
              <p>{tr("全部数据经 AES-256-GCM 加密后存为单个文件，仅保存在本机。")}</p>
            </div>
          </div>

          <div className="kv">
            <span className="kv-label">{tr("文件路径")}</span>
            <span className="kv-value mono">{info?.path ?? tr("加载中…")}</span>
            <button className="icon-btn sm" onClick={copyPath} title={tr("复制路径")} aria-label={tr("复制路径")}>
              <Icon name="copy" size={13} />
            </button>
          </div>
          <div className="kv">
            <span className="kv-label">{tr("文件状态")}</span>
            <span className="kv-value">
              <span className={`status-badge ${info?.exists ? 'ok' : 'err'}`}>
                <Icon name={info?.exists ? 'check' : 'alert'} size={11} />
                {info?.exists ? tr("文件存在") : tr("文件不存在")}
              </span>
            </span>
          </div>
          <div className="kv">
            <span className="kv-label">{tr("加密文件大小")}</span>
            <span className="kv-value">{info?.sizeHuman ?? '—'}</span>
          </div>

          <div className="card-actions">
            <button className="btn btn-secondary btn-sm" onClick={async () => { await RevealInFinder(); toast(tr("已在文件管理器中定位")); }}>
              <Icon name="folder" size={13} />{tr("在文件管理器中显示")}
            </button>
            <button className="btn btn-secondary btn-sm" onClick={chooseDir}>
              <Icon name="refresh" size={13} />{tr("更改存储位置")}
            </button>
          </div>
        </section>

        {/* 后台服务 */}
        <section className="card">
          <div className="card-head">
            <div className="ico"><Icon name="server" size={15} /></div>
            <div>
              <h3>{tr("后台服务")}</h3>
              <p>{tr("关掉窗口也能留在后台，浏览器扩展不用打开界面就能自动填充；两种运行方式可一键切换。")}</p>
            </div>
          </div>

          <div className="kv">
            <span className="kv-label">{tr("本地接口")}</span>
            <span className="kv-value row-between">
              <span className={`status-badge ${listening ? 'ok' : 'err'}`}>
                <Icon name={listening ? 'check' : 'alert'} size={11} />
                {listening ? tr("监听中") : tr("未启动")}
              </span>
              <span className="mono" style={{ fontSize: 12, color: 'var(--text-3)' }}>
                {svc && svc.servicePid > 0 ? svc.serviceAddr || svc.addr : svc?.addr || '127.0.0.1:4848'}
              </span>
            </span>
          </div>

          <div className="kv">
            <span className="kv-label">{tr("运行时长")}</span>
            <span className="kv-value">
              {svc?.running
                ? tr('{d} · 已处理 {n} 次扩展请求', { d: humanDuration(svc.uptimeSeconds), n: svc.requests })
                : svc && svc.servicePid > 0
                  ? tr("由后台进程提供，关掉界面不受影响")
                  : '—'}
            </span>
          </div>

          <div className="kv">
            <span className="kv-label">{tr("运行方式")}</span>
            <span className="kv-value">
              {svc && svc.servicePid > 0
                ? tr('服务模式 · 后台进程 pid {n}', { n: svc.servicePid })
                : tr("界面模式 · 由当前窗口提供接口")}
            </span>
          </div>

          <div className="kv">
            <span className="kv-label">{tr("关窗后驻留")}</span>
            <span className="kv-value row-between">
              <Switch
                checked={resident}
                label={tr("关闭窗口时最小化到 Dock / 任务栏，服务与自动填充保持可用")}
                onChange={async (v) => {
                  await SetKeepInBackground(v);
                  setResident(v);
                  toast(v ? tr("关窗后将留在后台运行") : tr("关窗将直接退出应用"), 'success');
                }}
              />
            </span>
          </div>

          <div className="kv">
            <span className="kv-label">{tr("开机自启")}</span>
            <span className="kv-value row-between">
              <Switch
                checked={autoStart}
                disabled={!!svc && !svc.autoStartSupport}
                label={svc && !svc.autoStartSupport ? tr("当前平台不支持") : tr("登录时以服务模式静默启动（无窗口）")}
                onChange={async (v) => {
                  try {
                    await SetAutoStart(v);
                    setAutoStartOn(v);
                    toast(v ? tr("已设置开机自启（服务模式）") : tr("已取消开机自启"), 'success');
                  } catch (err) {
                    toast(tr("设置失败：") + String(err), 'error');
                    setAutoStartOn(!v);
                  }
                }}
              />
            </span>
          </div>

          {svc && svc.servicePid > 0 && (
            <p className="form-hint" style={{ marginTop: 10, color: 'var(--warning)' }}>
              {tr("后台进程正在使用这份密码库：在这里修改条目，可能和它内存里的状态互相覆盖。 建议先「停用服务模式」再编辑。")}
            </p>
          )}

          <p className="form-hint" style={{ marginTop: 10 }}>
            {tr("服务模式不加载界面，常驻内存约 20–40MB（界面进程约 150MB 以上）， 关掉窗口不会影响浏览器扩展。切换时界面会自动关闭，从 Dock / 任务栏重新打开应用即可切回。")}
          </p>

          <div className="card-actions">
            <button
              className="btn btn-primary btn-sm"
              disabled={svcBusy || !svc}
              onClick={() => (svc && svc.servicePid > 0 ? setExitSvcOpen(true) : setEnterSvcOpen(true))}
            >
              <Icon name="server" size={13} />
              {svcBusy
                ? tr("切换中…")
                : svc && svc.servicePid > 0
                  ? tr("停用服务模式（界面接管）")
                  : tr("切换到服务模式")}
            </button>
            <button className="btn btn-secondary btn-sm" onClick={() => setQuitOpen(true)}>
              <Icon name="power" size={13} />{tr("退出应用")}
            </button>
          </div>
        </section>

        {/* 主密码与恢复码 */}
        <section className="card">
          <div className="card-head">
            <div className="ico"><Icon name="key" size={15} /></div>
            <div>
              <h3>{tr("主密码与恢复码")}</h3>
              <p>{tr("信封加密：改主密码只重新包裹密钥，不再重写整库数据。")}</p>
            </div>
          </div>

          <div className="kv">
            <span className="kv-label">{tr("加密格式")}</span>
            <span className="kv-value">
              {sec?.locked
                ? tr("已锁定")
                : sec?.format === 'v2'
                  ? tr('信封加密 v2 · {n} 个密钥槽', { n: sec.slotCount })
                  : tr("v1（下次用主密码解锁会自动升级）")}
            </span>
          </div>
          {sec?.vaultId && (
            <div className="kv">
              <span className="kv-label">{tr("密码库标识")}</span>
              <span className="kv-value"><code>{sec.vaultId.slice(0, 8)}</code>{tr("（多端据此判断是否同一份库）")}</span>
            </div>
          )}
          <div className="kv">
            <span className="kv-label">{tr("恢复码")}</span>
            <span className="kv-value">
              {sec?.hasRecovery ? tr("已设置 · 忘记主密码时可用它解锁") : tr("未设置")}
            </span>
          </div>

          <div className="card-actions">
            <button className="btn btn-secondary btn-sm" onClick={() => { setOldPw(''); setNewPw(''); setNewPw2(''); setPwOpen(true); }}>
              <Icon name="lock" size={13} />{tr("修改主密码")}
            </button>
            {sec?.hasRecovery ? (
              <button
                className="btn btn-ghost btn-sm"
                onClick={() => setRecRemoveOpen(true)}
              >
                <Icon name="trash" size={13} />{tr("移除恢复码")}
              </button>
            ) : (
              <button
                className="btn btn-ghost btn-sm"
                onClick={async () => {
                  try {
                    const code = await GenerateRecoveryCode();
                    setRecoveryCode(code);
                    setCodeOpen(true);
                    setSec((await GetVaultSecurityInfo()) as main.VaultSecurityInfo);
                  } catch (e) {
                    toast(tr("生成失败：") + String(e), 'error');
                  }
                }}
              >
                <Icon name="key" size={13} />{tr("生成恢复码")}
              </button>
            )}
          </div>
        </section>

        {/* 安全 */}
        <section className="card">
          <div className="card-head">
            <div className="ico"><Icon name="shield" size={15} /></div>
            <div>
              <h3>{tr("安全与隐私")}</h3>
              <p>{tr("空闲自动锁定、生物识别解锁与明文导出。")}</p>
            </div>
          </div>

          <div className="kv">
            <span className="kv-label">{tr("空闲自动锁定")}</span>
            <span className="kv-value">
              <select
                className="input"
                style={{ maxWidth: 200 }}
                value={autoLock}
                onChange={async (e) => {
                  const v = parseInt(e.target.value, 10);
                  await SetAutoLockMinutes(v);
                  setAutoLock(v);
                  toast(tr("已更新自动锁定时间"), 'success');
                }}
              >
                <option value={1}>{tr("1 分钟")}</option>
                <option value={5}>{tr("5 分钟")}</option>
                <option value={15}>{tr("15 分钟")}</option>
                <option value={30}>{tr("30 分钟")}</option>
                <option value={0}>{tr("永不自动锁定")}</option>
              </select>
            </span>
          </div>

          {bioSupported && (
            <div className="kv">
              <span className="kv-label">{tr("生物识别")}</span>
              <span className="kv-value">
                <Switch
                  checked={bioEnabled}
                  label={tr("允许使用触控 ID 解锁")}
                  onChange={async (v) => {
                    await SetEnableBiometrics(v);
                    setBioEnabled(v);
                    toast(v ? tr("已开启触控 ID 解锁") : tr("已关闭触控 ID 解锁"), 'success');
                  }}
                />
              </span>
            </div>
          )}

          <div className="kv">
            <span className="kv-label">{tr("操作日志")}</span>
            <span className="kv-value row-between">
              <Switch
                checked={auditEnabled}
                label={tr("记录敏感操作")}
                onChange={async (v) => {
                  await SetEnableAuditLog(v);
                  setAuditEnabled(v);
                }}
              />
              <button className="btn btn-ghost btn-sm" onClick={() => onNavigate('audit')}>
                {tr("查看日志")}<Icon name="external" size={12} />
              </button>
            </span>
          </div>

          <div className="kv">
            <span className="kv-label">{tr("站点图标")}</span>
            <span className="kv-value row-between">
              <Switch
                checked={faviconsOn}
                label={tr("按网址自动获取")}
                onChange={(v) => {
                  setFaviconsOn(v);
                  setFaviconEnabled(v);
                  toast(v ? tr("已开启站点图标") : tr("已改为显示首字母"), 'success');
                }}
              />
              <button
                className="btn btn-ghost btn-sm"
                disabled={!faviconsOn}
                onClick={async () => {
                  await ClearFaviconCache().catch(() => {});
                  refreshFavicons();
                  toast(tr("图标缓存已清除，重新进入列表后重新获取"), 'success');
                }}
              >
                <Icon name="trash" size={12} />{tr("清除缓存")}
              </button>
            </span>
          </div>

          <div className="card-actions">
            <button className="btn btn-secondary btn-sm" onClick={lockNow}>
              <Icon name="lock" size={13} />{tr("立即锁定")}
            </button>
            <button className="btn btn-danger-soft btn-sm" onClick={() => setExportOpen(true)}>
              <Icon name="import" size={13} />{tr("导出为明文 CSV")}
            </button>
          </div>
        </section>

        {/* 更多 */}
        <section className="card">
          <div className="card-head">
            <div className="ico"><Icon name="cloud" size={15} /></div>
            <div>
              <h3>{tr("扩展与同步")}</h3>
              <p>{tr("配置 WebDAV 多端同步，或安装浏览器自动填充插件。")}</p>
            </div>
          </div>
          <div className="card-actions" style={{ marginTop: 0 }}>
            <button className="btn btn-secondary btn-sm" onClick={() => onNavigate('sync')}>
              <Icon name="cloud" size={13} />{tr("云端同步")}
            </button>
            <button className="btn btn-secondary btn-sm" onClick={() => onNavigate('extension')}>
              <Icon name="puzzle" size={13} />{tr("浏览器插件")}
            </button>
          </div>
        </section>

        {/* 关于 */}
        <section className="card">
          <div className="card-head">
            <div className="ico"><Icon name="info" size={15} /></div>
            <div>
              <h3>{tr("关于 LocalPass")}</h3>
              <p>{tr("本地优先的密码管理器，云端只接触密文。")}</p>
            </div>
          </div>
          <div className="kv"><span className="kv-label">{tr("界面语言")}</span><span className="kv-value"><LangToggle /></span></div>
          <div className="kv"><span className="kv-label">{tr("数据加密")}</span><span className="kv-value">AES-256-GCM</span></div>
          <div className="kv"><span className="kv-label">{tr("密钥派生")}</span><span className="kv-value">Argon2id（t=1, m=64MB, p=4）</span></div>
          <div className="kv"><span className="kv-label">{tr("桌面框架")}</span><span className="kv-value">Wails v2 · Go + React 19</span></div>
          <div className="kv"><span className="kv-label">{tr("本地服务")}</span><span className="kv-value">{tr("127.0.0.1:4848（仅本机）")}</span></div>
        </section>

        {/* 软件更新 */}
        <UpdateCard />
      </div>

      <Dialog
        open={exportOpen}
        title={tr("导出为明文 CSV？")}
        description={tr("导出的文件包含全部密码明文，任何拿到文件的人都能读取。请仅在必要时导出，并在用完后立即删除。")}
        confirmText={tr("验证并导出")}
        danger
        busy={exporting}
        onCancel={() => { setExportOpen(false); setExportPw(''); }}
        onConfirm={doExport}
      >
        <div className="form-row">
          <label htmlFor="export-pw">{tr("输入主密码以确认")}</label>
          <input
            id="export-pw"
            className="input"
            type="password"
            placeholder={tr("主密码")}
            value={exportPw}
            autoFocus
            onChange={(e) => setExportPw(e.target.value)}
          />
        </div>
      </Dialog>

      <Dialog
        open={moveOpen}
        title={tr("移动密码库？")}
        description={newDir ? tr('新位置：{v}', { v: newDir }) : ''}
        confirmText={moving ? tr("处理中…") : tr("移动数据")}
        busy={moving}
        onCancel={() => setMoveOpen(false)}
        onConfirm={() => applyMove(true)}
      >
        <p className="form-hint" style={{ paddingBottom: 4 }}>
          {tr("移动会删除旧位置的文件；若希望保留一份备份，请选择「仅复制」。")}
        </p>
        <button className="btn btn-secondary btn-sm" onClick={() => applyMove(false)} disabled={moving}>
          {tr("仅复制，保留原文件")}
        </button>
      </Dialog>

      <Dialog
        open={quitOpen}
        title={tr("退出 LocalPass？")}
        description={tr("界面与本地服务会一并停止，浏览器扩展在你重新启动前无法自动填充。若只想腾出界面，点窗口关闭按钮即可最小化驻留。")}
        confirmText={tr("退出")}
        danger
        onCancel={() => setQuitOpen(false)}
        onConfirm={async () => { await QuitApp(); }}
      />

      <Dialog
        open={pwOpen}
        title={tr("修改主密码")}
        confirmText={pwBusy ? tr("处理中…") : tr("确认修改")}
        busy={pwBusy}
        onCancel={() => setPwOpen(false)}
        onConfirm={async () => {
          if (newPw !== newPw2) { toast(tr("两次输入的新密码不一致"), 'error'); return; }
          setPwBusy(true);
          try {
            await ChangeMasterPassword(oldPw, newPw);
            toast(tr("主密码已更新"), 'success');
            setPwOpen(false);
          } catch (e) {
            toast(String(e).replace(/^Error:\s*/, ''), 'error');
          } finally {
            setPwBusy(false);
          }
        }}
      >
        <div className="dialog-body">
          <p style={{ marginBottom: 12, fontSize: 13, opacity: 0.75 }}>
            {tr("只需重新包裹数据密钥，条目与历史记录都不会被重写，因此立即生效。")}
          </p>
          <label className="field-label">{tr("当前主密码")}</label>
          <input className="input" type="password" value={oldPw} onChange={(e) => setOldPw(e.target.value)} autoFocus />
          <label className="field-label" style={{ marginTop: 10 }}>{tr("新主密码（至少 8 位）")}</label>
          <input className="input" type="password" value={newPw} onChange={(e) => setNewPw(e.target.value)} />
          <label className="field-label" style={{ marginTop: 10 }}>{tr("再次输入新主密码")}</label>
          <input className="input" type="password" value={newPw2} onChange={(e) => setNewPw2(e.target.value)} />
        </div>
      </Dialog>

      <Dialog
        open={codeOpen}
        title={tr("请立即保存恢复码")}
        confirmText={tr("我已保存")}
        onConfirm={() => setCodeOpen(false)}
        onCancel={() => setCodeOpen(false)}
      >
        <div className="dialog-body">
          <div className="alert alert-warn" style={{ marginBottom: 12 }}>
            <Icon name="alert" size={14} />
            <div>{tr("这串恢复码")}<b>{tr("只显示这一次")}</b>{tr("，关闭后无法再次查看。忘记主密码时，它是唯一的解锁方式。")}</div>
          </div>
          <div
            style={{
              fontFamily: 'var(--font-mono, monospace)',
              fontSize: 15,
              letterSpacing: 1,
              padding: 14,
              borderRadius: 8,
              background: 'var(--color-background-secondary, rgba(0,0,0,.04))',
              userSelect: 'all',
              wordBreak: 'break-all',
            }}
          >
            {recoveryCode}
          </div>
          <button
            className="btn btn-secondary btn-sm"
            style={{ marginTop: 10 }}
            onClick={async () => {
              try {
                await navigator.clipboard.writeText(recoveryCode);
                toast(tr("已复制到剪贴板"), 'success');
              } catch {
                toast(tr("复制失败，请手动选中后复制"), 'error');
              }
            }}
          >
            <Icon name="copy" size={13} />{tr("复制恢复码")}
          </button>
        </div>
      </Dialog>

      <Dialog
        open={recRemoveOpen}
        title={tr("移除恢复码？")}
        confirmText={recBusy ? tr("移除中…") : tr("确认移除")}
        danger
        busy={recBusy}
        onCancel={() => setRecRemoveOpen(false)}
        onConfirm={async () => {
          setRecBusy(true);
          try {
            await RemoveRecoveryCode();
            setSec((await GetVaultSecurityInfo()) as main.VaultSecurityInfo);
            toast(tr("恢复码已移除"), 'success');
            setRecRemoveOpen(false);
          } catch (e) {
            toast(tr("移除失败：") + String(e).replace(/^Error:\s*/, ''), 'error');
          } finally {
            setRecBusy(false);
          }
        }}
      >
        <div className="dialog-body">
          <p style={{ fontSize: 13, lineHeight: 1.6 }}>
            {tr("移除后这串恢复码")}<b>{tr("立即失效")}</b>{tr("，之后只能用主密码解锁。如果你还没把恢复码保存到别处， 建议先取消并妥善保存。")}
          </p>
        </div>
      </Dialog>

      <Dialog
        open={enterSvcOpen}
        title={tr("切换到服务模式？")}
        confirmText={svcBusy ? tr("切换中…") : tr("切换并关闭界面")}
        busy={svcBusy}
        onCancel={() => setEnterSvcOpen(false)}
        onConfirm={async () => {
          setSvcBusy(true);
          try {
            await EnterServiceMode();
            // 成功时界面会被关闭，这里通常不会执行到
            toast(tr("已切换到服务模式"), 'success');
            setEnterSvcOpen(false);
          } catch (e) {
            toast(tr("切换失败：") + String(e).replace(/^Error:\s*/, ''), 'error');
            setEnterSvcOpen(false);
          } finally {
            setSvcBusy(false);
          }
        }}
      >
        <div className="dialog-body">
          <p style={{ fontSize: 13, lineHeight: 1.6 }}>
            {tr("切换后")}<b>{tr("界面会关闭")}</b>{tr("，由后台进程继续提供浏览器扩展接口（不加载界面，常驻内存约 20–40MB）。")}
          </p>
          <p style={{ fontSize: 13, lineHeight: 1.6, marginTop: 8 }}>
            {tr("为了让后台进程自动解锁，当前密钥会写入系统钥匙串。随时从 Dock / 任务栏重新打开应用即可切回界面模式。")}
          </p>
        </div>
      </Dialog>

      <Dialog
        open={exitSvcOpen}
        title={tr("停用服务模式？")}
        confirmText={svcBusy ? tr("处理中…") : tr("停用并接管")}
        busy={svcBusy}
        onCancel={() => setExitSvcOpen(false)}
        onConfirm={async () => {
          setSvcBusy(true);
          try {
            await ExitServiceMode();
            setSvc((await GetServiceStatus()) as main.ServiceStatus);
            toast(tr("已停用服务模式，接口由当前界面接管"), 'success');
            setExitSvcOpen(false);
          } catch (e) {
            toast(tr("停用失败：") + String(e).replace(/^Error:\s*/, ''), 'error');
          } finally {
            setSvcBusy(false);
          }
        }}
      >
        <div className="dialog-body">
          <p style={{ fontSize: 13, lineHeight: 1.6 }}>
            {tr("后台进程会停止，本地接口改由当前窗口提供。之后关闭界面（且未开启「关窗后驻留」）时， 浏览器扩展将无法自动填充。")}
          </p>
        </div>
      </Dialog>
    </div>
  );
}
