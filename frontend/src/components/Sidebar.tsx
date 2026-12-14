import { Icon, type IconName } from './icons';
import BrandMark from './BrandMark';
import { t as tr } from '../i18n';

export interface SidebarCounts {
  all: number;
  fav: number;
  trash: number;
  weak: number;
}

const LIB: Array<{ id: string; label: string; icon: IconName; countKey?: keyof SidebarCounts }> = [
  { id: 'all', label: tr("全部项目"), icon: 'database', countKey: 'all' },
  { id: 'fav', label: tr("收藏"), icon: 'star', countKey: 'fav' },
  { id: 'recent', label: tr("最近使用"), icon: 'clock' },
  { id: 'trash', label: tr("回收站"), icon: 'trash', countKey: 'trash' },
];

const CATS: Array<{ id: string; label: string; icon: IconName }> = [
  { id: 'login', label: tr("登录"), icon: 'key' },
  { id: 'passkey', label: tr("通行密钥"), icon: 'fingerprint' },
  { id: 'note', label: tr("安全笔记"), icon: 'note' },
  { id: 'card', label: tr("银行卡"), icon: 'card' },
];

export default function Sidebar({
  view,
  onView,
  counts,
  theme,
  onToggleTheme,
  onLock,
  onSync,
  syncing,
  syncLabel,
  updateAvailable,
}: {
  view: string;
  onView: (v: string) => void;
  counts: SidebarCounts;
  theme: 'light' | 'dark';
  onToggleTheme: () => void;
  onLock: () => void;
  onSync: () => void;
  syncing: boolean;
  syncLabel: string;
  /** 有新版本可用：在设置入口上点一个小标记，避免用户错过更新提示。 */
  updateAvailable?: boolean;
}) {
  return (
    <aside className="sidebar">
      <div className="brand">
        <div className="brand-mark"><BrandMark size={30} decorative /></div>
        <div className="brand-text">
          <strong>LocalPass</strong>
          <span>{tr("本地加密保险库")}</span>
        </div>
      </div>

      <nav className="nav">
        <div className="nav-group">
          <div className="nav-label">{tr("密码库")}</div>
          {LIB.map((n) => (
            <button
              key={n.id}
              className={`nav-item ${view === n.id ? 'active' : ''}`}
              onClick={() => onView(n.id)}
            >
              <Icon name={n.icon} size={15} />
              {n.label}
              {n.countKey && counts[n.countKey] > 0 && (
                <span className="count">{counts[n.countKey]}</span>
              )}
            </button>
          ))}
        </div>

        <div className="nav-group">
          <div className="nav-label">{tr("分类")}</div>
          {CATS.map((n) => (
            <button
              key={n.id}
              className={`nav-item ${view === n.id ? 'active' : ''}`}
              onClick={() => onView(n.id)}
            >
              <Icon name={n.icon} size={15} />
              {n.label}
            </button>
          ))}
        </div>

        <div className="nav-group">
          <div className="nav-label">{tr("工具")}</div>
          <button
            className={`nav-item ${view === 'health' ? 'active' : ''}`}
            onClick={() => onView('health')}
          >
            <Icon name="shield" size={15} />
            {tr("安全体检")}
            {counts.weak > 0 && <span className="badge">{counts.weak}</span>}
          </button>
          <button
            className={`nav-item ${view === 'import' ? 'active' : ''}`}
            onClick={() => onView('import')}
          >
            <Icon name="import" size={15} />
            {tr("导入与导出")}
          </button>
          <button
            className={`nav-item ${view === 'sync' ? 'active' : ''}`}
            onClick={() => onView('sync')}
          >
            <Icon name="cloud" size={15} />
            {tr("云端同步")}
          </button>
          <button
            className={`nav-item ${view === 'extension' ? 'active' : ''}`}
            onClick={() => onView('extension')}
          >
            <Icon name="puzzle" size={15} />
            {tr("浏览器插件")}
          </button>
          <button
            className={`nav-item ${view === 'audit' ? 'active' : ''}`}
            onClick={() => onView('audit')}
          >
            <Icon name="note" size={15} />
            {tr("操作日志")}
          </button>
        </div>
      </nav>

      <div className="sidebar-foot">
        <button className="sync-pill" onClick={onSync} disabled={syncing} title={tr("立即同步云端数据")}>
          <span className={`dot ${syncing ? 'busy' : ''}`} />
          {syncLabel}
        </button>
        <div className="foot-actions">
          <button className="icon-btn" onClick={onToggleTheme} title={tr("切换外观")} aria-label={tr("切换外观")}>
            <Icon name={theme === 'dark' ? 'sun' : 'moon'} size={15} />
          </button>
          <button
            className={`icon-btn ${view === 'settings' ? 'active' : ''}`}
            onClick={() => onView('settings')}
            title={updateAvailable ? tr("设置（有新版本）") : tr("设置")}
            aria-label={updateAvailable ? tr("设置（有新版本）") : tr("设置")}
            style={{
              position: 'relative',
              ...(view === 'settings' ? { background: 'var(--surface-3)', color: 'var(--text)' } : {}),
            }}
          >
            <Icon name="settings" size={15} />
            {updateAvailable && (
              <span
                aria-hidden
                style={{
                  position: 'absolute',
                  top: 3,
                  right: 3,
                  width: 6,
                  height: 6,
                  borderRadius: 999,
                  background: 'rgb(34, 197, 94)',
                  boxShadow: '0 0 0 2px var(--surface)',
                }}
              />
            )}
          </button>
          <div className="spacer" />
          <button className="icon-btn" onClick={onLock} title={tr("锁定密码库 ⌘L")} aria-label={tr("锁定密码库")}>
            <Icon name="lock" size={15} />
          </button>
        </div>
      </div>
    </aside>
  );
}
