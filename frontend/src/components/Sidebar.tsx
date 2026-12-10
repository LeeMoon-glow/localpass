import { Icon, type IconName } from './icons';
import BrandMark from './BrandMark';

export interface SidebarCounts {
  all: number;
  fav: number;
  trash: number;
  weak: number;
}

const LIB: Array<{ id: string; label: string; icon: IconName; countKey?: keyof SidebarCounts }> = [
  { id: 'all', label: '全部项目', icon: 'database', countKey: 'all' },
  { id: 'fav', label: '收藏', icon: 'star', countKey: 'fav' },
  { id: 'recent', label: '最近使用', icon: 'clock' },
  { id: 'trash', label: '回收站', icon: 'trash', countKey: 'trash' },
];

const CATS: Array<{ id: string; label: string; icon: IconName }> = [
  { id: 'login', label: '登录', icon: 'key' },
  { id: 'passkey', label: '通行密钥', icon: 'fingerprint' },
  { id: 'note', label: '安全笔记', icon: 'note' },
  { id: 'card', label: '银行卡', icon: 'card' },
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
}) {
  return (
    <aside className="sidebar">
      <div className="brand">
        <div className="brand-mark"><BrandMark size={30} decorative /></div>
        <div className="brand-text">
          <strong>LocalPass</strong>
          <span>本地加密保险库</span>
        </div>
      </div>

      <nav className="nav">
        <div className="nav-group">
          <div className="nav-label">密码库</div>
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
          <div className="nav-label">分类</div>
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
          <div className="nav-label">工具</div>
          <button
            className={`nav-item ${view === 'health' ? 'active' : ''}`}
            onClick={() => onView('health')}
          >
            <Icon name="shield" size={15} />
            安全体检
            {counts.weak > 0 && <span className="badge">{counts.weak}</span>}
          </button>
          <button
            className={`nav-item ${view === 'import' ? 'active' : ''}`}
            onClick={() => onView('import')}
          >
            <Icon name="import" size={15} />
            导入与导出
          </button>
          <button
            className={`nav-item ${view === 'sync' ? 'active' : ''}`}
            onClick={() => onView('sync')}
          >
            <Icon name="cloud" size={15} />
            云端同步
          </button>
          <button
            className={`nav-item ${view === 'extension' ? 'active' : ''}`}
            onClick={() => onView('extension')}
          >
            <Icon name="puzzle" size={15} />
            浏览器插件
          </button>
          <button
            className={`nav-item ${view === 'audit' ? 'active' : ''}`}
            onClick={() => onView('audit')}
          >
            <Icon name="note" size={15} />
            操作日志
          </button>
        </div>
      </nav>

      <div className="sidebar-foot">
        <button className="sync-pill" onClick={onSync} disabled={syncing} title="立即同步云端数据">
          <span className={`dot ${syncing ? 'busy' : ''}`} />
          {syncLabel}
        </button>
        <div className="foot-actions">
          <button className="icon-btn" onClick={onToggleTheme} title="切换外观" aria-label="切换外观">
            <Icon name={theme === 'dark' ? 'sun' : 'moon'} size={15} />
          </button>
          <button
            className={`icon-btn ${view === 'settings' ? 'active' : ''}`}
            onClick={() => onView('settings')}
            title="设置"
            aria-label="设置"
            style={view === 'settings' ? { background: 'var(--surface-3)', color: 'var(--text)' } : undefined}
          >
            <Icon name="settings" size={15} />
          </button>
          <div className="spacer" />
          <button className="icon-btn" onClick={onLock} title="锁定密码库 ⌘L" aria-label="锁定密码库">
            <Icon name="lock" size={15} />
          </button>
        </div>
      </div>
    </aside>
  );
}
