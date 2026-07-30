import { useState, useEffect } from 'react';
import './App.css';
import PasswordsView from './components/PasswordsView';
import './components/PasswordsView.css';
import FavoritesView from './components/FavoritesView';
import SyncView from './components/SyncView';
import ExtensionView from './components/ExtensionView';
import ImportView from './components/ImportView';
import SettingsView from './components/SettingsView';
import AuditLogView from './components/AuditLogView';
import { 
  IsVaultInitialized, 
  IsUnlocked,
  UnlockVault, 
  InitVault,
  Lock,
  GetAutoLockMinutes,
  IsBiometricSupported,
  GetEnableBiometrics,
  UnlockWithBiometrics
} from '../wailsjs/go/main/App';

function App() {
  const [activeTab, setActiveTab] = useState('passwords');
  const [isInitialized, setIsInitialized] = useState<boolean | null>(null);
  const [isUnlocked, setIsUnlocked] = useState(false);
  const [password, setPassword] = useState('');
  const [error, setError] = useState('');
  const [biometricSupported, setBiometricSupported] = useState(false);

  useEffect(() => {
    checkState();
  }, []);

  const checkState = async () => {
    const init = await IsVaultInitialized();
    setIsInitialized(init);
    if (init) {
      const unlocked = await IsUnlocked();
      setIsUnlocked(unlocked);
      
      const bioSupported = await IsBiometricSupported();
      if (bioSupported) {
        const bioEnabled = await GetEnableBiometrics();
        setBiometricSupported(bioEnabled);
      } else {
        setBiometricSupported(false);
      }
    }
  };

  // ── Auto-Lock Timer (Configurable inactivity) ──
  useEffect(() => {
    if (!isUnlocked) return;
    
    let lastActivity = Date.now();
    let timeoutMs = 5 * 60 * 1000; // default 5 minutes
    
    GetAutoLockMinutes().then(minutes => {
      timeoutMs = minutes * 60 * 1000;
    });
    
    // Throttle activity updates to save CPU
    let throttleTimer: number | null = null;
    const updateActivity = () => {
      if (!throttleTimer) {
        lastActivity = Date.now();
        throttleTimer = window.setTimeout(() => { throttleTimer = null; }, 1000);
      }
    };

    window.addEventListener('mousemove', updateActivity, { passive: true });
    window.addEventListener('keydown', updateActivity, { passive: true });
    
    const interval = setInterval(async () => {
      if (timeoutMs > 0 && (Date.now() - lastActivity > timeoutMs)) {
        await Lock();
        window.location.reload();
      }
    }, 30000); // Check every 30 seconds
    
    return () => {
      window.removeEventListener('mousemove', updateActivity);
      window.removeEventListener('keydown', updateActivity);
      clearInterval(interval);
    };
  }, [isUnlocked]);

  const handleUnlock = async (e: React.FormEvent) => {
    e.preventDefault();
    setError('');
    try {
      await UnlockVault(password);
      setIsUnlocked(true);
      setPassword('');
    } catch (err) {
      setError(String(err));
    }
  };

  const handleBiometricUnlock = async () => {
    setError('');
    try {
      await UnlockWithBiometrics();
      setIsUnlocked(true);
    } catch (err) {
      setError(String(err));
    }
  };

  const handleInit = async (e: React.FormEvent) => {
    e.preventDefault();
    setError('');
    try {
      await InitVault(password);
      setIsInitialized(true);
      setIsUnlocked(true);
      setPassword('');
    } catch (err) {
      setError(String(err));
    }
  };

  if (isInitialized === null) {
    return <div className="app-container glass-panel"><div className="welcome-view">Loading...</div></div>;
  }

  if (!isUnlocked) {
    return (
      <div className="app-container glass-panel">
        <div className="welcome-view">
          <h1 className="welcome-title">{isInitialized ? '解锁 LocalPass' : '初始化密码库'}</h1>
          <p className="welcome-desc" style={{ marginBottom: '2rem' }}>
            {isInitialized ? '请输入主密码以解密您的数据。' : '设置一个强大的主密码，请务必牢记，因为没有任何恢复手段。'}
          </p>
          <form onSubmit={isInitialized ? handleUnlock : handleInit} className="unlock-form">
            <input 
              type="password" 
              className="password-input"
              placeholder="请输入主密码..." 
              value={password}
              onChange={(e) => setPassword(e.target.value)}
              autoFocus
            />
            {error && <div className="error-msg">{error}</div>}
            <button type="submit" className="primary-btn">
              {isInitialized ? '🔓 密码解锁' : '✨ 创建并加密'}
            </button>
            {isInitialized && biometricSupported && (
              <button 
                type="button" 
                className="primary-btn" 
                style={{ marginTop: '0.8rem', background: 'rgba(255,255,255,0.1)', color: 'white' }}
                onClick={handleBiometricUnlock}
              >
                👆 触控 ID / 生物识别解锁
              </button>
            )}
          </form>
        </div>
      </div>
    );
  }

  return (
    <div className="app-container glass-panel">
      {/* Sidebar */}
      <div className="sidebar">
        <div className="sidebar-header">
          <div className="icon">🛡️</div>
          LocalPass
        </div>
        
        <div 
          className={`nav-item ${activeTab === 'passwords' ? 'active' : ''}`}
          onClick={() => setActiveTab('passwords')}
        >
          🔑 全部密码
        </div>
        <div 
          className={`nav-item ${activeTab === 'favorites' ? 'active' : ''}`}
          onClick={() => setActiveTab('favorites')}
        >
          ⭐ 收藏
        </div>
        <div 
          className={`nav-item ${activeTab === 'import' ? 'active' : ''}`}
          onClick={() => setActiveTab('import')}
        >
          📥 导入密码
        </div>

        <div 
          className={`nav-item ${activeTab === 'sync' ? 'active' : ''}`}
          onClick={() => setActiveTab('sync')}
        >
          ☁️ 云端同步
        </div>
        <div 
          className={`nav-item ${activeTab === 'extension' ? 'active' : ''}`}
          onClick={() => setActiveTab('extension')}
        >
          🧩 浏览器插件
        </div>
        <div 
          className={`nav-item ${activeTab === 'audit' ? 'active' : ''}`}
          onClick={() => setActiveTab('audit')}
        >
          📝 操作日志
        </div>
        <div 
          className={`nav-item ${activeTab === 'settings' ? 'active' : ''}`}
          onClick={() => setActiveTab('settings')}
        >
          ⚙️ 设置
        </div>
      </div>

      {/* Main Content */}
      <div className="main-content">
        {activeTab === 'passwords' && <PasswordsView />}
        {activeTab === 'favorites' && <FavoritesView />}
        {activeTab === 'sync' && <SyncView />}
        {activeTab === 'import' && <ImportView />}
        {activeTab === 'extension' && <ExtensionView />}
        {activeTab === 'audit' && <AuditLogView />}
        {activeTab === 'settings' && <SettingsView />}
      </div>
    </div>
  );
}

export default App;
