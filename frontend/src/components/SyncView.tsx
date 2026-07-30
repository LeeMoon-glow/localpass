import { useState, useEffect } from 'react';
import { GetSyncConfig, UpdateSyncConfig, PerformOneDriveAuth, PerformGDriveAuth, GetRemoteFileInfo, GetRemoteUserInfo } from '../../wailsjs/go/main/App';
import './SyncView.css';

export default function SyncView() {
  const [provider, setProvider] = useState('none');
  const [syncSettings, setSyncSettings] = useState<Record<string, string>>({});
  const [syncStatus, setSyncStatus] = useState('');
  
  // Advanced settings
  const [syncMode, setSyncMode] = useState('auto'); // auto, manual
  const [syncStrategy, setSyncStrategy] = useState('merge'); // merge, overwrite
  // Cloud Info State
  const [remoteInfo, setRemoteInfo] = useState<any>(null);
  const [userInfo, setUserInfo] = useState<string>('');
  const [fetchingInfo, setFetchingInfo] = useState(false);


  useEffect(() => {
    GetSyncConfig().then((res: any) => {
      const p = res[0] || 'none';
      setProvider(p);
      const settings = res[1] || {};
      setSyncSettings(settings);
      if (settings.syncMode) setSyncMode(settings.syncMode);
      if (settings.syncStrategy) setSyncStrategy(settings.syncStrategy);
      
      if (provider !== 'none') {
        fetchRemoteInfo();
      }
    });
  }, []);

  const fetchRemoteInfo = async () => {
    setFetchingInfo(true);
    try {
      const info = await GetRemoteFileInfo();
      setRemoteInfo(info);
      try {
        const user = await GetRemoteUserInfo();
        setUserInfo(user);
      } catch (e) {
        setUserInfo('');
      }
    } catch (err) {
      setRemoteInfo(null);
      setUserInfo('');
    }
    setFetchingInfo(false);
  };

  const handleSaveConfig = async (providerId: string) => {
    setSyncStatus('保存并连接中...');
    try {
      const payload = { ...syncSettings, syncMode, syncStrategy };
      await UpdateSyncConfig(providerId === 'none' ? '' : providerId, payload);
      setSyncStatus('✅ 设置已保存');
      if (providerId !== 'none') {
        fetchRemoteInfo();
      }
      setTimeout(() => setSyncStatus(''), 3000);
    } catch (err) {
      setSyncStatus('❌ 保存失败: ' + err);
    }
  };

  const handleStartOneDriveOAuth = async () => {
    setSyncStatus('正在浏览器中打开授权页面，请稍候...');
    try {
      const refreshToken = await PerformOneDriveAuth();
      if (refreshToken) {
        setSyncSettings(prev => ({ ...prev, refreshToken }));
        setSyncStatus('✅ OneDrive 授权成功！请点击保存并测试连接。');
      }
    } catch (err) {
      setSyncStatus('❌ 授权失败或已取消: ' + err);
    }
  };

  const handleStartGDriveOAuth = async () => {
    setSyncStatus('正在浏览器中打开授权页面，请稍候...');
    try {
      const refreshToken = await PerformGDriveAuth();
      if (refreshToken) {
        setSyncSettings(prev => ({ ...prev, refreshToken }));
        setSyncStatus('✅ Google Drive 授权成功！请点击保存并测试连接。');
      }
    } catch (err) {
      setSyncStatus('❌ 授权失败或已取消: ' + err);
    }
  };

  const providers = [
    { id: 'none', name: '仅本地存储', icon: '💾' },
    { id: 'gdrive', name: 'Google Drive (OAuth)', icon: '☁️' },
    { id: 'onedrive', name: 'OneDrive (OAuth)', icon: '☁️' },
    { id: 'aliyunpan', name: '阿里云盘', icon: '☁️' },
    { id: 'oss', name: 'S3 / 对象存储', icon: '🪣' },
    { id: 'webdav', name: 'WebDAV (坚果云/NAS)', icon: '🌐' },
  ];

  return (
    <div className="view-container">
      <div className="view-header">
        <h2 style={{ fontSize: '1.5rem', fontWeight: 600 }}>云端同步配置</h2>
      </div>

      <div className="sync-layout" style={{ display: 'flex', gap: '2rem', marginTop: '1rem', flex: 1, minHeight: 0 }}>
        <div className="provider-list" style={{ minWidth: '240px' }}>
          <h3 style={{ fontSize: '1rem', color: 'var(--text-secondary)', marginBottom: '1rem' }}>选择同步引擎</h3>
          {providers.map(p => (
            <div 
              key={p.id} 
              className={`provider-card ${provider === p.id ? 'active' : ''}`}
              onClick={() => setProvider(p.id)}
              style={{ 
                padding: '0.8rem 1rem', 
                background: provider === p.id ? 'rgba(16, 185, 129, 0.15)' : 'rgba(0,0,0,0.2)', 
                borderRadius: '8px', 
                marginBottom: '0.8rem', 
                cursor: 'pointer', 
                border: provider === p.id ? '1px solid var(--primary)' : '1px solid transparent', 
                display: 'flex', 
                alignItems: 'center', 
                gap: '0.8rem',
                transition: 'all 0.2s ease'
              }}
            >
              <span className="provider-icon" style={{ fontSize: '1.2rem' }}>{p.icon}</span>
              <span style={{ fontWeight: 500, color: provider === p.id ? 'var(--primary)' : 'var(--text-primary)' }}>{p.name}</span>
            </div>
          ))}
        </div>

        <div className="provider-config glass-panel" style={{ flex: 1, padding: '2rem', display: 'flex', flexDirection: 'column', gap: '1.5rem', overflowY: 'auto' }}>
          {/* 高阶同步设置区 */}
          {provider !== 'none' && (
            <div style={{ marginBottom: '1.5rem', paddingBottom: '1.5rem', borderBottom: '1px solid rgba(255,255,255,0.1)' }}>
              <h3 style={{ marginBottom: '1rem', fontSize: '1.1rem', color: 'var(--primary)' }}>⚙️ 高级同步设置</h3>
              <div className="info-row" style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', marginBottom: '1rem' }}>
                <span className="info-label" style={{ color: 'var(--text-secondary)' }}>触发机制</span>
                <select 
                  value={syncMode} 
                  onChange={(e) => setSyncMode(e.target.value)}
                  style={{ padding: '0.4rem 0.8rem', background: 'rgba(0,0,0,0.2)', border: '1px solid rgba(255,255,255,0.1)', color: 'white', borderRadius: '6px', outline: 'none' }}
                >
                  <option value="auto">全自动 (修改时推送, 启动时拉取)</option>
                  <option value="manual">纯手动 (需点击同步按钮)</option>
                </select>
              </div>
              <p style={{ fontSize: '0.85rem', color: 'var(--text-secondary)' }}>
                说明：基于时间戳的全量内存合并策略已自动启用，解决多端冲突无数据丢失，密码采用唯一 UUID 真实删除，不占多余空间。
              </p>
            </div>
          )}

          {provider === 'none' && (
            <div className="config-empty">
              <h3 style={{ fontSize: '1.2rem', marginBottom: '0.5rem' }}>本地存储模式</h3>
              <p className="config-desc" style={{ color: 'var(--text-secondary)', lineHeight: 1.6 }}>您的密码库仅安全地保存在本地设备上。在配置外部同步提供商之前，数据绝对不会离开您的电脑。</p>
              <button className="primary-btn" style={{ marginTop: '1.5rem' }} onClick={() => handleSaveConfig('none')}>保存模式</button>
            </div>
          )}
          
          {provider === 'gdrive' && (
            <div className="config-form" style={{ display: 'flex', flexDirection: 'column', gap: '1rem' }}>
              <h3 style={{ fontSize: '1.2rem', marginBottom: '0.5rem' }}>Google Drive</h3>
              <p className="config-desc" style={{ color: 'var(--text-secondary)', lineHeight: 1.6 }}>通过 Google OAuth 授权连接，密码库将安全地存储在 Google Drive 隐藏的 AppData 文件夹中。</p>
              
              <div style={{ display: 'flex', flexDirection: 'column', gap: '0.8rem', background: 'rgba(0,0,0,0.1)', padding: '1rem', borderRadius: '8px' }}>
                {syncSettings.refreshToken ? (
                  <div style={{ textAlign: 'center', padding: '0.5rem' }}>
                    <p style={{ color: '#10b981', fontWeight: 600, marginBottom: '0.5rem' }}>✅ 已成功授权 Google Drive</p>
                    {userInfo && <p style={{ fontSize: '0.9rem', color: 'var(--text-secondary)' }}>登录账号: {userInfo}</p>}
                    <button className="secondary-btn" style={{ marginTop: '1rem' }} onClick={() => setSyncSettings({...syncSettings, refreshToken: ''})}>重新授权 / 切换账号</button>
                  </div>
                ) : (
                  <button className="primary-btn" style={{ width: '100%', marginTop: '0.5rem', background: 'rgba(16, 185, 129, 0.15)', color: '#10b981', border: '1px solid #10b981' }} onClick={handleStartGDriveOAuth}>
                    🚀 一键授权连接 Google Drive
                  </button>
                )}
              </div>
              <button className="primary-btn" style={{ width: 'fit-content', marginTop: '1rem' }} onClick={() => handleSaveConfig('gdrive')}>💾 保存并测试连接</button>
            </div>
          )}
          
          {provider === 'onedrive' && (
            <div className="config-form" style={{ display: 'flex', flexDirection: 'column', gap: '1rem' }}>
              <h3 style={{ fontSize: '1.2rem', marginBottom: '0.5rem' }}>Microsoft OneDrive (个人版)</h3>
              <p className="config-desc" style={{ color: 'var(--text-secondary)', lineHeight: 1.6 }}>已原生支持 OneDrive 个人版 OAuth。点击获取登录代码，并在浏览器中输入代码即可完成一键绑定。</p>
              
              <div style={{ display: 'flex', flexDirection: 'column', gap: '0.8rem', background: 'rgba(0,0,0,0.1)', padding: '1rem', borderRadius: '8px' }}>
                {syncSettings.refreshToken ? (
                  <div style={{ textAlign: 'center', padding: '0.5rem' }}>
                    <p style={{ color: '#10b981', fontWeight: 600, marginBottom: '0.5rem' }}>✅ 已成功授权 OneDrive</p>
                    {userInfo && <p style={{ fontSize: '0.9rem', color: 'var(--text-secondary)' }}>登录账号: {userInfo}</p>}
                    <button className="secondary-btn" style={{ marginTop: '1rem' }} onClick={() => setSyncSettings({...syncSettings, refreshToken: ''})}>重新授权 / 切换账号</button>
                  </div>
                ) : (
                  <button className="primary-btn" style={{ width: '100%', marginTop: '0.5rem', background: 'rgba(16, 185, 129, 0.15)', color: '#10b981', border: '1px solid #10b981' }} onClick={handleStartOneDriveOAuth}>
                    🚀 一键授权连接 OneDrive
                  </button>
                )}
              </div>

              <button className="primary-btn" style={{ width: 'fit-content', marginTop: '1rem' }} onClick={() => handleSaveConfig('onedrive')}>💾 保存并测试连接</button>
            </div>
          )}
          
          {provider === 'aliyunpan' && (
            <div className="config-form" style={{ display: 'flex', flexDirection: 'column', gap: '1rem' }}>
              <h3 style={{ fontSize: '1.2rem', marginBottom: '0.5rem' }}>阿里云盘 (AliyunPan)</h3>
              <p className="config-desc" style={{ color: 'var(--text-secondary)', lineHeight: 1.6 }}>填入您从阿里云盘获取的 Refresh Token。云端只能接收到 AES 加密后的乱码文件，无法解密。</p>
              <input className="form-input" style={{ width: '100%', padding: '0.8rem', background: 'rgba(0,0,0,0.2)', border: '1px solid rgba(255,255,255,0.1)', color: 'white', borderRadius: '6px' }} placeholder="输入 Refresh Token..." value={syncSettings.refreshToken || ''} onChange={e => setSyncSettings({...syncSettings, refreshToken: e.target.value})} />
              <button className="primary-btn" style={{ width: 'fit-content', marginTop: '1rem' }} onClick={() => handleSaveConfig('aliyunpan')}>保存并连接</button>
            </div>
          )}
          
          {provider === 'oss' && (
            <div className="config-form" style={{ display: 'flex', flexDirection: 'column', gap: '1rem' }}>
              <h3 style={{ fontSize: '1.2rem', marginBottom: '0.5rem' }}>S3 / 对象存储</h3>
              <p className="config-desc" style={{ color: 'var(--text-secondary)', lineHeight: 1.6 }}>支持 AWS S3、阿里云 OSS、腾讯云 COS、MinIO 等兼容 S3 的存储桶。</p>
              
              <div style={{ display: 'flex', flexDirection: 'column', gap: '0.8rem' }}>
                <input className="form-input" style={{ padding: '0.8rem', background: 'rgba(0,0,0,0.2)', border: '1px solid rgba(255,255,255,0.1)', color: 'white', borderRadius: '6px' }} placeholder="Endpoint URL (例如 https://s3.amazonaws.com)" value={syncSettings.endpoint || ''} onChange={e => setSyncSettings({...syncSettings, endpoint: e.target.value})} />
                <input className="form-input" style={{ padding: '0.8rem', background: 'rgba(0,0,0,0.2)', border: '1px solid rgba(255,255,255,0.1)', color: 'white', borderRadius: '6px' }} placeholder="Region (例如 us-east-1)" value={syncSettings.region || ''} onChange={e => setSyncSettings({...syncSettings, region: e.target.value})} />
                <input className="form-input" style={{ padding: '0.8rem', background: 'rgba(0,0,0,0.2)', border: '1px solid rgba(255,255,255,0.1)', color: 'white', borderRadius: '6px' }} placeholder="Bucket Name" value={syncSettings.bucket || ''} onChange={e => setSyncSettings({...syncSettings, bucket: e.target.value})} />
                <input className="form-input" style={{ padding: '0.8rem', background: 'rgba(0,0,0,0.2)', border: '1px solid rgba(255,255,255,0.1)', color: 'white', borderRadius: '6px' }} placeholder="Access Key ID" value={syncSettings.accessKey || ''} onChange={e => setSyncSettings({...syncSettings, accessKey: e.target.value})} />
                <input className="form-input" style={{ padding: '0.8rem', background: 'rgba(0,0,0,0.2)', border: '1px solid rgba(255,255,255,0.1)', color: 'white', borderRadius: '6px' }} type="password" placeholder="Secret Access Key" value={syncSettings.secretKey || ''} onChange={e => setSyncSettings({...syncSettings, secretKey: e.target.value})} />
              </div>

              <button className="primary-btn" style={{ width: 'fit-content', marginTop: '1rem' }} onClick={() => handleSaveConfig('oss')}>保存并连接</button>
            </div>
          )}
          
          {provider === 'webdav' && (
            <div className="config-form" style={{ display: 'flex', flexDirection: 'column', gap: '1rem' }}>
              <h3 style={{ fontSize: '1.2rem', marginBottom: '0.5rem' }}>WebDAV (坚果云 / NAS)</h3>
              <p className="config-desc" style={{ color: 'var(--text-secondary)', lineHeight: 1.6 }}>使用标准 WebDAV 协议将加密库同步。坚果云用户请在官网“安全设置”中生成专用应用密码。</p>
              
              <div style={{ display: 'flex', flexDirection: 'column', gap: '0.8rem' }}>
                <input className="form-input" style={{ padding: '0.8rem', background: 'rgba(0,0,0,0.2)', border: '1px solid rgba(255,255,255,0.1)', color: 'white', borderRadius: '6px' }} placeholder="Server URL (例如 https://dav.jianguoyun.com/dav/)" value={syncSettings.endpoint || ''} onChange={e => setSyncSettings({...syncSettings, endpoint: e.target.value})} />
                <input className="form-input" style={{ padding: '0.8rem', background: 'rgba(0,0,0,0.2)', border: '1px solid rgba(255,255,255,0.1)', color: 'white', borderRadius: '6px' }} placeholder="Username (邮箱帐号)" value={syncSettings.username || ''} onChange={e => setSyncSettings({...syncSettings, username: e.target.value})} />
                <input className="form-input" style={{ padding: '0.8rem', background: 'rgba(0,0,0,0.2)', border: '1px solid rgba(255,255,255,0.1)', color: 'white', borderRadius: '6px' }} type="password" placeholder="Password (坚果云应用密码)" value={syncSettings.password || ''} onChange={e => setSyncSettings({...syncSettings, password: e.target.value})} />
              </div>
              
              <button className="primary-btn" style={{ width: 'fit-content', marginTop: '1rem' }} onClick={() => handleSaveConfig('webdav')}>保存并连接</button>
            </div>
          )}

          {syncStatus && <div style={{ fontSize: '0.95rem', color: syncStatus.startsWith('❌') ? 'var(--danger)' : '#10b981', marginTop: '1rem', fontWeight: 600, padding: '0.5rem', background: 'rgba(0,0,0,0.2)', borderRadius: '4px', borderLeft: syncStatus.startsWith('❌') ? '4px solid var(--danger)' : '4px solid #10b981' }}>{syncStatus}</div>}

          {provider !== 'none' && (
            <div className="remote-info-panel" style={{ marginTop: '2rem', background: 'rgba(0,0,0,0.2)', padding: '1.5rem', borderRadius: '12px', border: '1px solid rgba(255,255,255,0.05)' }}>
              <h4 style={{ margin: '0 0 1rem 0', color: 'var(--primary)', fontSize: '1.1rem' }}>☁️ 云端密码库状态</h4>
              {fetchingInfo ? (
                <p style={{ color: 'var(--text-secondary)', fontSize: '0.9rem' }}>正在查询云端文件...</p>
              ) : remoteInfo ? (
                <div style={{ display: 'flex', flexDirection: 'column', gap: '0.8rem', fontSize: '0.95rem' }}>
                  <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center' }}>
                    <span style={{ color: 'var(--text-secondary)' }}>云端文件大小:</span>
                    <span style={{ fontWeight: '500' }}>{(remoteInfo.size / 1024).toFixed(2)} KB</span>
                  </div>
                  <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center' }}>
                    <span style={{ color: 'var(--text-secondary)' }}>最后更新时间:</span>
                    <span style={{ fontWeight: '500' }}>{new Date(remoteInfo.lastModified).toLocaleString()}</span>
                  </div>
                  {remoteInfo.webUrl && (
                    <button 
                      className="secondary-btn" 
                      style={{ marginTop: '0.5rem', background: 'rgba(59, 130, 246, 0.1)', color: '#3b82f6', border: '1px solid rgba(59, 130, 246, 0.3)' }} 
                      onClick={() => window.open(remoteInfo.webUrl, '_blank')}
                    >
                      🌐 在浏览器中查看网盘文件
                    </button>
                  )}
                </div>
              ) : (
                <p style={{ color: '#ef4444', fontSize: '0.9rem', background: 'rgba(239, 68, 68, 0.1)', padding: '0.8rem', borderRadius: '6px' }}>未能获取到云端文件，可能是首次同步还未上传，或配置已失效。</p>
              )}
              <button className="icon-btn" style={{ marginTop: '1rem', width: '100%', padding: '0.5rem', fontSize: '0.9rem' }} onClick={fetchRemoteInfo}>🔄 刷新云端状态</button>
            </div>
          )}
        </div>
      </div>
    </div>
  );
}
