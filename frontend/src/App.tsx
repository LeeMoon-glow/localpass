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
  const [syncLabel, setSyncLabel] = useState('已同步');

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
    setSyncLabel('正在同步…');
    try {
      await TriggerManualSync();
      setDataVersion((v) => v + 1);
      setSyncLabel('已同步 · 刚刚');
      toast('云端同步完成', 'success');
    } catch (err) {
      setSyncLabel('同步失败');
      toast('同步失败：' + String(err), 'error');
    } finally {
      setSyncing(false);
    }
  };

  /* ------------------------------ 渲染 ------------------------------ */

  if (initialized === null) {
    return <div className="unlock-screen"><div className="unlock-card"><p>正在加载密码库…</p></div></div>;
  }

  if (!unlocked) {
    return (
      <div className="unlock-screen">
        <div className="unlock-card">
          <div className="unlock-mark"><BrandMark size={52} decorative /></div>
          <h1>{initialized ? '解锁 LocalPass' : '创建密码库'}</h1>
          <p>{initialized ? '输入主密码以解密你的保险库' : '设置一个强主密码，遗忘后数据无法恢复'}</p>

          <form onSubmit={submit}>
            {recoveryMode ? (
              <input
                className="input"
                type="text"
                placeholder="恢复码（格式 XXXX-XXXX-…）"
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
                placeholder="主密码"
                value={password}
                onChange={(e) => setPassword(e.target.value)}
                autoFocus
                autoComplete="current-password"
              />
            )}
            {error && <div className="unlock-err">{error}</div>}
            <button className="btn btn-primary" type="submit" disabled={submitting}>
              {submitting ? '处理中…' : recoveryMode ? '用恢复码解锁' : initialized ? '解锁' : '创建并加密'}
            </button>
            {initialized && biometric && !recoveryMode && (
              <button className="btn btn-secondary" type="button" onClick={unlockByBiometric}>
                <Icon name="fingerprint" size={15} />使用触控 ID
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
                {recoveryMode ? '改用主密码' : '忘记主密码？用恢复码解锁'}
              </button>
            )}
          </form>

          <div className="unlock-hint">
            数据仅存于本机 · 主密码不会被上传{initialized ? ' · 恢复码可在「设置」中生成' : ''}
          </div>
        </div>
      </div>
    );
  }

  const isLibrary = LIBRARY_VIEWS.has(view);
  const noDetail = isLibrary && !detailOpen;

  return (
    <div
      className={`app ${isLibrary ? '' : 'tool-mode'} ${noDetail ? 'no-detail' : ''}`}
      style={{ '--list-w': `${listW}px` } as React.CSSProperties}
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
  );
}

export default function App() {
  return (
    <ToastProvider>
      <Shell />
    </ToastProvider>
  );
}
