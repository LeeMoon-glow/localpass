import { useState, useEffect } from 'react';
import { GetVaultInfo, RevealInFinder, Lock, GetAutoLockMinutes, SetAutoLockMinutes, ExportCSV, IsBiometricSupported, GetEnableBiometrics, SetEnableBiometrics, GetEnableAuditLog, SetEnableAuditLog } from '../../wailsjs/go/main/App';
import './SettingsView.css';

interface VaultInfo {
  path: string;
  sizeBytes: number;
  sizeHuman: string;
  exists: boolean;
}

export default function SettingsView() {
  const [info, setInfo] = useState<VaultInfo | null>(null);
  const [copied, setCopied] = useState(false);
  const [revealed, setRevealed] = useState(false);
  const [autoLockMinutes, setAutoLockMinutesState] = useState<number>(5);
  const [biometricSupported, setBiometricSupported] = useState(false);
  const [biometricEnabled, setBiometricEnabled] = useState(false);
  const [auditLogEnabled, setAuditLogEnabled] = useState(false);
  const [showExportConfirm, setShowExportConfirm] = useState(false);
  const [errorMessage, setErrorMessage] = useState<string | null>(null);

  useEffect(() => {
    GetVaultInfo().then((v) => setInfo(v as VaultInfo));
    GetAutoLockMinutes().then(setAutoLockMinutesState);
    
    IsBiometricSupported().then(supported => {
      setBiometricSupported(supported);
      if (supported) {
        GetEnableBiometrics().then(setBiometricEnabled);
      }
    });

    GetEnableAuditLog().then(setAuditLogEnabled);
  }, []);

  const handleCopyPath = async () => {
    if (!info) return;
    await navigator.clipboard.writeText(info.path);
    setCopied(true);
    setTimeout(() => setCopied(false), 2000);
  };

  const handleReveal = async () => {
    await RevealInFinder();
    setRevealed(true);
    setTimeout(() => setRevealed(false), 2000);
  };

  const handleLock = async () => {
    await Lock();
    window.location.reload();
  };

  const handleChangeLockTime = async (e: React.ChangeEvent<HTMLSelectElement>) => {
    const val = parseInt(e.target.value, 10);
    await SetAutoLockMinutes(val);
    setAutoLockMinutesState(val);
  };

  const handleToggleBiometric = async (e: React.ChangeEvent<HTMLInputElement>) => {
    const checked = e.target.checked;
    await SetEnableBiometrics(checked);
    setBiometricEnabled(checked);
  };

  const handleToggleAuditLog = async (e: React.ChangeEvent<HTMLInputElement>) => {
    const checked = e.target.checked;
    await SetEnableAuditLog(checked);
    setAuditLogEnabled(checked);
  };

  const handleExportCSV = async () => {
    setShowExportConfirm(true);
  };

  const confirmExport = async () => {
    setShowExportConfirm(false);
    try {
      const csvStr = await ExportCSV();
      const blob = new Blob([csvStr], { type: 'text/csv;charset=utf-8;' });
      const url = URL.createObjectURL(blob);
      const link = document.createElement('a');
      link.href = url;
      link.setAttribute('download', 'localpass_export.csv');
      document.body.appendChild(link);
      link.click();
      document.body.removeChild(link);
    } catch (err) {
      console.error("Export failed:", err);
      setErrorMessage("导出失败：" + String(err));
    }
  };

  return (
    <div className="view-container">
      <div className="view-header">
        <h2 style={{ fontSize: '1.5rem', fontWeight: 600 }}>设置</h2>
      </div>

      <div className="settings-sections">

        {/* ── Vault Storage ── */}
        <section className="settings-section glass-panel">
          <div className="section-header">
            <span className="section-icon">🗄️</span>
            <div>
              <h3>密码库存储位置</h3>
              <p className="section-desc">所有密码均以 AES-256-GCM 整体加密，仅以单个文件的形式存储在本地。</p>
            </div>
          </div>

          <div className="info-grid">
            <div className="info-row">
              <span className="info-label">文件路径</span>
              <div className="info-value-row">
                <code className="path-code">{info?.path ?? '加载中…'}</code>
                <button
                  className="icon-action-btn"
                  title={copied ? '已复制！' : '复制路径'}
                  onClick={handleCopyPath}
                >
                  {copied ? '✔️' : '📋'}
                </button>
              </div>
            </div>

            <div className="info-row">
              <span className="info-label">文件状态</span>
              <span className="info-badge" style={{ background: info?.exists ? 'rgba(16,185,129,0.15)' : 'rgba(239,68,68,0.15)', color: info?.exists ? '#10b981' : '#ef4444' }}>
                {info?.exists ? '✅ 文件存在' : '⚠️ 文件不存在'}
              </span>
            </div>

            <div className="info-row">
              <span className="info-label">加密文件大小</span>
              <span className="info-value">{info?.sizeHuman ?? '—'}</span>
            </div>
          </div>

          <div className="section-actions">
            <button className="reveal-btn" onClick={handleReveal}>
              {revealed ? '✔️ 已在文件管理器中打开' : '📂 在文件管理器中显示'}
            </button>
          </div>
        </section>

        {/* ── Security ── */}
        <section className="settings-section glass-panel">
          <div className="section-header">
            <span className="section-icon">🔐</span>
            <div>
              <h3>安全与隐私</h3>
              <p className="section-desc">配置空闲锁定策略与密码库操作，或将所有数据解密导出。</p>
            </div>
          </div>
          
          <div className="info-grid" style={{ marginBottom: '1.5rem' }}>
            <div className="info-row">
              <span className="info-label">空闲自动锁定</span>
              <div className="info-value-row">
                <select 
                  value={autoLockMinutes} 
                  onChange={handleChangeLockTime}
                  style={{ background: 'rgba(0,0,0,0.2)', color: 'var(--text-primary)', border: '1px solid rgba(255,255,255,0.1)', padding: '0.4rem 0.8rem', borderRadius: '4px', outline: 'none' }}
                >
                  <option value={1}>1 分钟</option>
                  <option value={5}>5 分钟</option>
                  <option value={15}>15 分钟</option>
                  <option value={30}>30 分钟</option>
                  <option value={0}>永不自动锁定</option>
                </select>
              </div>
            </div>

            {biometricSupported && (
              <div className="info-row" style={{ marginTop: '0.5rem' }}>
                <span className="info-label">生物识别解锁 (Touch ID / Hello)</span>
                <div className="info-value-row" style={{ display: 'flex', alignItems: 'center' }}>
                  <label style={{ display: 'flex', alignItems: 'center', cursor: 'pointer', gap: '0.5rem' }}>
                    <input 
                      type="checkbox" 
                      checked={biometricEnabled}
                      onChange={handleToggleBiometric}
                      style={{ width: '16px', height: '16px', accentColor: '#10b981' }}
                    />
                    <span>允许使用指纹解锁密码库</span>
                  </label>
                </div>
              </div>
            )}
          </div>
          
          <div className="section-actions">
            <button className="lock-btn" onClick={handleLock}>
              🔒 立即锁定密码库
            </button>
            <button className="reveal-btn" onClick={handleExportCSV}>
              📦 导出为明文 CSV
            </button>
          </div>
        </section>

        {/* ── Audit Log ── */}
        <section className="settings-section glass-panel">
          <div className="section-header">
            <span className="section-icon">📝</span>
            <div>
              <h3>操作日志 (Audit Log)</h3>
              <p className="section-desc">记录密码库访问、指纹授权及插件填充行为，方便安全溯源。</p>
            </div>
          </div>
          <div className="info-grid">
            <div className="info-row">
              <span className="info-label">记录开关</span>
              <div className="info-value-row">
                <label style={{ display: 'flex', alignItems: 'center', cursor: 'pointer', gap: '0.5rem' }}>
                  <input 
                    type="checkbox" 
                    checked={auditLogEnabled}
                    onChange={handleToggleAuditLog}
                    style={{ width: '16px', height: '16px', accentColor: '#10b981' }}
                  />
                  <span>开启敏感操作日志记录</span>
                </label>
              </div>
            </div>
          </div>
        </section>

        {/* ── About ── */}
        <section className="settings-section glass-panel">
          <div className="section-header">
            <span className="section-icon">ℹ️</span>
            <div>
              <h3>关于 LocalPass</h3>
              <p className="section-desc">本地优先的密码管理器，完全开源，零云端依赖。</p>
            </div>
          </div>
          <div className="about-grid">
            <div className="about-row"><span>加密算法</span><span>AES-256-GCM</span></div>
            <div className="about-row"><span>密钥派生</span><span>Argon2id</span></div>
            <div className="about-row"><span>桌面框架</span><span>Wails (Go + React)</span></div>
            <div className="about-row"><span>本地 API</span><span>127.0.0.1:4848</span></div>
          </div>
        </section>

      </div>

      {showExportConfirm && (
        <div style={{
          position: 'fixed',
          top: 0, left: 0, right: 0, bottom: 0,
          background: 'rgba(0,0,0,0.5)',
          display: 'flex',
          alignItems: 'center',
          justifyContent: 'center',
          zIndex: 1000
        }}>
          <div className="glass-panel" style={{ padding: '2rem', maxWidth: '300px', textAlign: 'center' }}>
            <h3 style={{ margin: '0 0 1rem 0' }}>确认导出</h3>
            <p style={{ margin: '0 0 1.5rem 0', color: '#cbd5e1' }}>这会将您所有的密码以明文形式导出到一个 CSV 文件中。请确保导出后妥善保管该文件，不要泄露给他人。确定要导出吗？</p>
            <div style={{ display: 'flex', gap: '1rem', justifyContent: 'center' }}>
              <button 
                onClick={() => setShowExportConfirm(false)}
                style={{ padding: '0.5rem 1rem', background: 'rgba(255,255,255,0.1)', border: 'none', borderRadius: '6px', color: 'white', cursor: 'pointer' }}
              >
                取消
              </button>
              <button 
                onClick={confirmExport}
                style={{ padding: '0.5rem 1rem', background: 'rgba(239, 68, 68, 0.8)', border: 'none', borderRadius: '6px', color: 'white', cursor: 'pointer' }}
              >
                确定导出
              </button>
            </div>
          </div>
        </div>
      )}

      {errorMessage && (
        <div style={{
          position: 'fixed',
          top: 0, left: 0, right: 0, bottom: 0,
          background: 'rgba(0,0,0,0.5)',
          display: 'flex',
          alignItems: 'center',
          justifyContent: 'center',
          zIndex: 1000
        }}>
          <div className="glass-panel" style={{ padding: '2rem', maxWidth: '300px', textAlign: 'center' }}>
            <h3 style={{ margin: '0 0 1rem 0' }}>错误</h3>
            <p style={{ margin: '0 0 1.5rem 0', color: '#cbd5e1' }}>{errorMessage}</p>
            <button 
              onClick={() => setErrorMessage(null)}
              style={{ padding: '0.5rem 1rem', background: 'rgba(255,255,255,0.1)', border: 'none', borderRadius: '6px', color: 'white', cursor: 'pointer' }}
            >
              关闭
            </button>
          </div>
        </div>
      )}
    </div>
  );
}
