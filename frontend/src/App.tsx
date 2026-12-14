import { useCallback, useEffect, useRef, useState } from 'react';
import './styles/theme.css';
import { EventsOn } from '../wailsjs/runtime';
import {
  IsVaultInitialized,
  IsUnlocked,
  UnlockVault,
  InitVault,
  Lock,
  GetAutoLockMinutes,
  IsBiometricSupported,
  GetEnableBiometrics,
  UnlockWithBiometrics,
  UnlockWithRecoveryCode,
  TriggerManualSync,
  IsWindowActive,
} from '../wailsjs/go/main/App';
import type { core } from '../wailsjs/go/models';
import Sidebar, { type SidebarCounts } from './components/Sidebar';
import LibraryView from './components/LibraryView';
import BrandMark from './components/BrandMark';
import { clampListWidth, LIST_DEFAULT } from './components/PaneResizer';
import { Icon } from './components/icons';
import { ToastProvider, useToast } from './components/ui';
import SettingsView from './components/SettingsView';
import SyncView from './components/SyncView';
import ImportView from './components/ImportView';
import ExtensionView from './components/ExtensionView';
import AuditLogView from './components/AuditLogView';
import { I18nProvider, LangToggle, t as tr } from './i18n';

// 准入失败告警：桌面端检测到本地接口被拒的请求时通过 security:alert 推过来。
// 字段与 core.AuthFailureSummary 对应。
interface SecurityAlert {
  count: number;
  reason: string;
  remoteAddr: string;
  origin: string;
  userAgent: string;
  path: string;
  tokenState: string;
  last: number;
}

// ShellFrame 把告警条放在内容上方（占位而非覆盖）：
// 早先试过 position:fixed 浮层，结果压住了侧边栏顶部与列表标题栏。
function ShellFrame({ alert, onDismiss, onOpenLog, children }: {
  alert: SecurityAlert | null;
  onDismiss: () => void;
  onOpenLog: () => void;
  children: React.ReactNode;
}) {
  if (!alert) return <>{children}</>;
  return (
    <div style={{ display: 'flex', flexDirection: 'column', height: '100vh', overflow: 'hidden' }}>
      <SecurityBanner alert={alert} onDismiss={onDismiss} onOpenLog={onOpenLog} />
      <div style={{ flex: 1, minHeight: 0, display: 'flex', flexDirection: 'column' }}>{children}</div>
    </div>
  );
}

function SecurityBanner({ alert, onDismiss, onOpenLog }: { alert: SecurityAlert; onDismiss: () => void; onOpenLog: () => void }) {
  return (
    <div
      role="alert"
      style={{
        display: 'flex',
        gap: 12,
        alignItems: 'flex-start',
        margin: 0,
        padding: '10px 14px',
        borderRadius: 0,
        // 作为顶部通栏：只留底边线，避免压住/挤开左右栏的圆角视觉
        border: 'none',
        borderBottom: '1px solid rgba(220, 38, 38, .35)',
        background: 'rgba(220, 38, 38, .08)',
        color: 'var(--text)',
        fontSize: 13,
        lineHeight: 1.6,
      }}
    >
      <Icon name="alert" size={16} />
      <div style={{ flex: 1 }}>
        <div style={{ fontWeight: 600 }}>{tr('检测到未授权的本地访问')}</div>
        <div style={{ color: 'var(--text-2)' }}>
          {tr('最近 {count} 次请求被拒绝：{path}', { count: String(alert.count), path: alert.path || '—' })}
          <br />
          {tr('来源 {remote} · Origin {origin}', { remote: alert.remoteAddr || '—', origin: alert.origin || '—' })}
        </div>
        <div style={{ color: 'var(--text-3)', marginTop: 2 }}>
          {tr('如非本人操作，请更换扩展配对令牌，并检查本机是否有可疑程序。')}
        </div>
      </div>
      <button className="btn btn-ghost btn-sm" onClick={onOpenLog}>{tr('打开操作日志')}</button>
      <button className="btn btn-ghost btn-sm" onClick={onDismiss} aria-label={tr('知道了')}>{tr('知道了')}</button>
    </div>
  );
}

const LIBRARY_VIEWS = new Set(['all', 'fav', 'recent', 'trash', 'login', 'passkey', 'note', 'card', 'health']);

function Shell() {
  const toast = useToast();

  const [initialized, setInitialized] = useState<boolean | null>(null);
  const [unlocked, setUnlocked] = useState(false);
  const [password, setPassword] = useState('');
  const [recoveryMode, setRecoveryMode] = useState(false);
  const [recoveryCode, setRecoveryCode] = useState('');
  const [error, setError] = useState('');
  const [biometric, setBiometric] = useState(false);
  const [submitting, setSubmitting] = useState(false);

  const [view, setView] = useState('all');
  const [counts, setCounts] = useState<SidebarCounts>({ all: 0, fav: 0, trash: 0, weak: 0 });
  const [dataVersion, setDataVersion] = useState(0);
  const [syncing, setSyncing] = useState(false);
  const [syncLabel, setSyncLabel] = useState(tr("已同步"));

  const [secAlert, setSecAlert] = useState<SecurityAlert | null>(null);
  // 有新版本：只在侧栏设置入口上点一个标记，真正的下载入口在设置页。
  const [updateVer, setUpdateVer] = useState<string>('');

  // 更新检查在 Go 侧启动后延迟执行（见 updater_app.go），发现新版本才发这个事件。
  // 这里只做提示，不打扰当前操作：toast + 设置入口的小圆点。
  useEffect(() => {
    const off = EventsOn('update:available', (payload: core.UpdateInfo) => {
      if (!payload?.latest) return;
      setUpdateVer(payload.latest);
      toast(tr('新版本 {v} 可用 · 到设置里下载', { v: payload.latest }), 'info');
    });
    return () => { if (typeof off === 'function') off(); };
  }, [toast]);

  // 有请求被拒 → 顶部告警条 + toast。事件来自 app.go 的 notifyAuthFailure，
  // 连发的探测已在 Go 侧聚合成一条，这里不会刷屏。
  useEffect(() => {
    const off = EventsOn('security:alert', (payload: SecurityAlert) => {
      if (!payload) return;
      setSecAlert(payload);
      toast(tr('检测到未授权的本地访问'), 'error');
    });
    return () => { if (typeof off === 'function') off(); };
  }, [toast]);

  const [theme, setTheme] = useState<'light' | 'dark'>(() => {
    try {
      const saved = localStorage.getItem('lp-theme');
      if (saved === 'light' || saved === 'dark') return saved;
    } catch { /* 忽略 */ }
    /* 浅色优先：首次启动固定浅色，用户切换后以本地记录为准 */
    return 'light';
  });

  useEffect(() => {
    document.documentElement.dataset.theme = theme;
    try { localStorage.setItem('lp-theme', theme); } catch { /* 忽略 */ }
  }, [theme]);

  /* ------------------------------ 列表栏宽度 ------------------------------ */

  const [listW, setListW] = useState<number>(() => {
    try {
      const raw = localStorage.getItem('lp-list-w');
      const n = raw ? parseInt(raw, 10) : NaN;
      if (Number.isFinite(n)) return clampListWidth(n);
    } catch { /* 忽略 */ }
    return clampListWidth(LIST_DEFAULT);
  });

  useEffect(() => {
    try { localStorage.setItem('lp-list-w', String(listW)); } catch { /* 忽略 */ }
  }, [listW]);

  /* ------------------------------ 详情栏开合 ------------------------------ */

  const [detailOpen, setDetailOpen] = useState<boolean>(() => {
    try {
      const saved = localStorage.getItem('lp-detail-open');
      if (saved === '0') return false;
      if (saved === '1') return true;
    } catch { /* 忽略 */ }
    return true;
  });

  useEffect(() => {
    try { localStorage.setItem('lp-detail-open', detailOpen ? '1' : '0'); } catch { /* 忽略 */ }
  }, [detailOpen]);

  /* 窗口变化后重新收敛，避免列表被拖宽后把详情栏挤出视口 */
  useEffect(() => {
    const onResize = () => {
      setListW((w) => {
        const next = clampListWidth(w);
        return next === w ? w : next;
      });
    };
    window.addEventListener('resize', onResize);
    return () => window.removeEventListener('resize', onResize);
  }, []);

  /* ------------------------------ 外部变更刷新 ------------------------------ */

  /* 浏览器扩展写入、云同步合并后，后端会广播 vault:changed。
     一次写入往往连带触发后台上传，所以这里做去抖，把连发的几次合并成一次重载。 */
  const reloadTimer = useRef<number | null>(null);
  const lastReloadAt = useRef(0);

  const scheduleReload = useCallback((delay: number) => {
    if (reloadTimer.current) window.clearTimeout(reloadTimer.current);
    reloadTimer.current = window.setTimeout(() => {
      reloadTimer.current = null;
      lastReloadAt.current = Date.now();
      setDataVersion((v) => v + 1);
    }, delay);
  }, []);

  useEffect(() => {
    const off = EventsOn('vault:changed', () => {
      scheduleReload(220);
    });
    return () => {
      if (typeof off === 'function') off();
      if (reloadTimer.current) {
        window.clearTimeout(reloadTimer.current);
        reloadTimer.current = null;
      }
    };
  }, [scheduleReload]);

  /* 兜底：WebView 在窗口隐藏时可能延迟派发事件，回到窗口时补一次。
     2 秒内刚刷过就跳过，避免来回切窗口时反复重载。 */
  useEffect(() => {
    if (!unlocked) return;
    const onFocus = () => {
      if (Date.now() - lastReloadAt.current < 2000) return;
      scheduleReload(150);
    };
    window.addEventListener('focus', onFocus);
    return () => window.removeEventListener('focus', onFocus);
  }, [unlocked, scheduleReload]);

  /* ------------------------------ 启动状态 ------------------------------ */

  const checkState = useCallback(async () => {
    const init = await IsVaultInitialized();
    setInitialized(init);
    if (!init) return;
    const open = await IsUnlocked();
    setUnlocked(open);
    if (open) setDataVersion((v) => v + 1);

    const supported = await IsBiometricSupported();
    if (supported) {
      const enabled = await GetEnableBiometrics();
      setBiometric(enabled);
    }
  }, []);

  useEffect(() => { checkState(); }, [checkState]);

  /* ------------------------------ 自动锁定 ------------------------------ */

  useEffect(() => {
    if (!unlocked) return;
    let lastActivity = Date.now();
    let timeoutMs = 5 * 60 * 1000;
    GetAutoLockMinutes().then((m) => { timeoutMs = m * 60 * 1000; });

    let throttle: number | null = null;
    const touch = () => {
      if (!throttle) {
        lastActivity = Date.now();
        throttle = window.setTimeout(() => { throttle = null; }, 1000);
      }
    };
    window.addEventListener('mousemove', touch, { passive: true });
    window.addEventListener('keydown', touch, { passive: true });

    const interval = window.setInterval(async () => {
      if (timeoutMs <= 0 || Date.now() - lastActivity <= timeoutMs) return;
      /* 窗口最小化 = 用户把应用丢到后台常驻（扩展还要用它填密码），
         此时不该按空闲锁定，否则一关窗扩展就失效。回到前台继续计时。 */
      const active = await IsWindowActive().catch(() => true);
      if (!active) {
        lastActivity = Date.now();
        return;
      }
      await Lock();
      window.location.reload();
    }, 30000);

    return () => {
      window.removeEventListener('mousemove', touch);
      window.removeEventListener('keydown', touch);
      clearInterval(interval);
    };
  }, [unlocked]);

  /* ------------------------------ 快捷键 ------------------------------ */

  const lockVault = useCallback(async () => {
    await Lock();
    window.location.reload();
  }, []);

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      const meta = e.metaKey || e.ctrlKey;
      if (!meta) return;
      if (e.key.toLowerCase() === 'k') {
        e.preventDefault();
        if (!LIBRARY_VIEWS.has(view)) setView('all');
        window.dispatchEvent(new Event('lp:focus-search'));
      }
      if (e.key.toLowerCase() === 'l') {
        e.preventDefault();
        lockVault();
      }
      if (e.key.toLowerCase() === 'i') {
        e.preventDefault();
        if (LIBRARY_VIEWS.has(view)) setDetailOpen((v) => !v);
      }
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, [view, lockVault]);

  /* ------------------------------ 解锁 / 初始化 ------------------------------ */

  const submit = async (e: React.FormEvent) => {
    e.preventDefault();
    if (submitting) return;
    setError('');
    setSubmitting(true);
    try {
      if (initialized) {
        if (recoveryMode) await UnlockWithRecoveryCode(recoveryCode);
        else await UnlockVault(password);
      } else {
        await InitVault(password);
      }
      setPassword('');
      setRecoveryCode('');
      setRecoveryMode(false);
      setInitialized(true);
      setUnlocked(true);
      setDataVersion((v) => v + 1);
    } catch (err) {
      setError(String(err).replace(/^Error:\s*/, ''));
    } finally {
      setSubmitting(false);
    }
  };

  const unlockByBiometric = async () => {
    setError('');
    try {
      await UnlockWithBiometrics();
      setUnlocked(true);
      setDataVersion((v) => v + 1);
    } catch (err) {
      setError(String(err));
    }
  };

  /* ------------------------------ 同步 ------------------------------ */

  const manualSync = async () => {
    if (syncing) return;
    setSyncing(true);
    setSyncLabel(tr("正在同步…"));
    try {
      await TriggerManualSync();
      setDataVersion((v) => v + 1);
      setSyncLabel(tr("已同步 · 刚刚"));
      toast(tr("云端同步完成"), 'success');
    } catch (err) {
      setSyncLabel(tr("同步失败"));
      toast(tr("同步失败：") + String(err), 'error');
    } finally {
      setSyncing(false);
    }
  };

  /* ------------------------------ 渲染 ------------------------------ */

  if (initialized === null) {
    return <div className="unlock-screen"><div className="unlock-card"><p>{tr("正在加载密码库…")}</p></div></div>;
  }

  if (!unlocked) {
    return (
      <ShellFrame
        alert={secAlert}
        onDismiss={() => setSecAlert(null)}
        onOpenLog={() => setSecAlert(null)}
      >
      <div className="unlock-screen">
        <div className="unlock-card">
          <div className="unlock-mark"><BrandMark size={52} decorative /></div>
          <h1>{initialized ? tr("解锁 LocalPass") : tr("创建密码库")}</h1>
          <p>{initialized ? tr("输入主密码以解密你的保险库") : tr("设置一个强主密码，遗忘后数据无法恢复")}</p>

          <form onSubmit={submit}>
            {recoveryMode ? (
              <input
                className="input"
                type="text"
                placeholder={tr("恢复码（格式 XXXX-XXXX-…）")}
                value={recoveryCode}
                onChange={(e) => setRecoveryCode(e.target.value)}
                autoFocus
                autoComplete="off"
                spellCheck={false}
              />
            ) : (
              <input
                className="input"
                type="password"
                placeholder={tr("主密码")}
                value={password}
                onChange={(e) => setPassword(e.target.value)}
                autoFocus
                autoComplete="current-password"
              />
            )}
            {error && <div className="unlock-err">{error}</div>}
            <button className="btn btn-primary" type="submit" disabled={submitting}>
              {submitting ? tr("处理中…") : recoveryMode ? tr("用恢复码解锁") : initialized ? tr("解锁") : tr("创建并加密")}
            </button>
            {initialized && biometric && !recoveryMode && (
              <button className="btn btn-secondary" type="button" onClick={unlockByBiometric}>
                <Icon name="fingerprint" size={15} />{tr("使用触控 ID")}
              </button>
            )}
            {initialized && (
              <button
                className="btn btn-ghost"
                type="button"
                onClick={() => {
                  setRecoveryMode((v) => !v);
                  setError('');
                }}
              >
                {recoveryMode ? tr("改用主密码") : tr("忘记主密码？用恢复码解锁")}
              </button>
            )}
          </form>

          <div className="unlock-hint">
            {tr("数据仅存于本机 · 主密码不会被上传")}{initialized ? tr(" · 恢复码可在「设置」中生成") : ''}
          </div>
          {/* 语言切换必须出现在解锁页：非中文用户第一眼看到的就是这一屏，
              入口只在设置里的话，得先读懂中文界面才能进去改语言。 */}
          <div style={{ marginTop: 14, display: 'flex', justifyContent: 'center' }}>
            <LangToggle compact />
          </div>
        </div>
      </div>
      </ShellFrame>
    );
  }

  const isLibrary = LIBRARY_VIEWS.has(view);
  const noDetail = isLibrary && !detailOpen;

  return (
      <ShellFrame
        alert={secAlert}
        onDismiss={() => setSecAlert(null)}
        onOpenLog={() => { setSecAlert(null); setView('audit'); }}
      >
      <div
        className={`app ${isLibrary ? '' : 'tool-mode'} ${noDetail ? 'no-detail' : ''}`}
        style={{ '--list-w': `${listW}px`, height: '100%' } as React.CSSProperties}
      >
      <Sidebar
        view={view}
        onView={setView}
        counts={counts}
        theme={theme}
        onToggleTheme={() => setTheme((t) => (t === 'dark' ? 'light' : 'dark'))}
        onLock={lockVault}
        onSync={manualSync}
        syncing={syncing}
        syncLabel={syncLabel}
        updateAvailable={!!updateVer}
      />

      {isLibrary ? (
        <LibraryView
          view={view}
          dataVersion={dataVersion}
          onCounts={setCounts}
          listWidth={listW}
          onListWidth={setListW}
          detailOpen={detailOpen}
          onDetailOpen={setDetailOpen}
        />
      ) : view === 'settings' ? (
        <SettingsView onNavigate={setView} />
      ) : view === 'sync' ? (
        <SyncView />
      ) : view === 'import' ? (
        <ImportView onImported={() => setDataVersion((v) => v + 1)} />
      ) : view === 'extension' ? (
        <ExtensionView />
      ) : (
        <AuditLogView />
      )}
      </div>
      </ShellFrame>
  );
}

export default function App() {
  return (
    <I18nProvider>
      <ToastProvider>
        <Shell />
      </ToastProvider>
    </I18nProvider>
  );
}
