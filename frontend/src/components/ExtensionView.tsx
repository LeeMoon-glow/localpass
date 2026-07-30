import React, { useState, useEffect } from 'react';
import { DetectBrowsers, ExportExtension } from '../../wailsjs/go/main/App';
import './PasswordsView.css'; // Reuse some standard styles

const ExtensionView: React.FC = () => {
  const [browsers, setBrowsers] = useState<string[]>([]);
  const [status, setStatus] = useState<string>('');
  const [loading, setLoading] = useState(false);

  useEffect(() => {
    DetectBrowsers().then(detected => {
      setBrowsers(detected || []);
    }).catch(console.error);
  }, []);

  const handleExport = async () => {
    setLoading(true);
    setStatus('');
    try {
      const destDir = await ExportExtension();
      setStatus(`✅ 成功提取插件至: ${destDir}`);
    } catch (err) {
      setStatus(`❌ 导出失败: ${String(err)}`);
    } finally {
      setLoading(false);
    }
  };

  return (
    <div style={{ padding: '2rem', maxWidth: '800px', margin: '0 auto', color: '#fff' }}>
      <h2 style={{ marginBottom: '1.5rem', display: 'flex', alignItems: 'center', gap: '0.5rem' }}>
        🧩 浏览器插件安装
      </h2>
      
      <div className="glass-panel" style={{ padding: '1.5rem', marginBottom: '2rem', background: 'rgba(255,255,255,0.05)' }}>
        <h3 style={{ marginBottom: '1rem', color: '#10b981' }}>第一步：提取插件</h3>
        <p style={{ marginBottom: '1rem', color: 'var(--text-secondary)' }}>
          点击下方按钮，我们会将 LocalPass 浏览器扩展解压到您的 <strong>Downloads</strong> (下载) 文件夹中，并自动弹开该目录。
        </p>
        
        {browsers.length > 0 && (
          <div style={{ marginBottom: '1.5rem', padding: '0.8rem', background: 'rgba(0,0,0,0.2)', borderRadius: '8px' }}>
            <span style={{ color: 'var(--text-secondary)' }}>已检测到您的系统安装了以下浏览器：</span>
            <div style={{ marginTop: '0.5rem', display: 'flex', gap: '0.5rem' }}>
              {browsers.map(b => (
                <span key={b} style={{ background: 'rgba(16, 185, 129, 0.2)', color: '#10b981', padding: '0.2rem 0.6rem', borderRadius: '4px', fontSize: '0.85rem' }}>
                  {b}
                </span>
              ))}
            </div>
          </div>
        )}

        <button 
          className="primary-btn" 
          onClick={handleExport} 
          disabled={loading}
          style={{ padding: '0.8rem 1.5rem', fontSize: '1rem' }}
        >
          {loading ? '正在提取...' : '📥 一键提取并打开插件目录'}
        </button>

        {status && (
          <div style={{ marginTop: '1rem', fontSize: '0.9rem', color: status.startsWith('✅') ? '#10b981' : '#ef4444' }}>
            {status}
          </div>
        )}
      </div>

      <div className="glass-panel" style={{ padding: '1.5rem', background: 'rgba(255,255,255,0.05)' }}>
        <h3 style={{ marginBottom: '1rem', color: '#10b981' }}>第二步：加载到浏览器</h3>
        <p style={{ marginBottom: '1.5rem', color: 'var(--text-secondary)' }}>由于安全限制，未上架扩展商店的插件需要通过“开发者模式”手动加载。</p>
        
        <div style={{ display: 'flex', flexDirection: 'column', gap: '1.5rem' }}>
          <div style={{ display: 'flex', gap: '1rem' }}>
            <div style={{ width: '32px', height: '32px', borderRadius: '50%', background: 'rgba(16, 185, 129, 0.2)', color: '#10b981', display: 'flex', alignItems: 'center', justifyContent: 'center', flexShrink: 0, fontWeight: 'bold' }}>1</div>
            <div>
              <h4 style={{ marginBottom: '0.3rem' }}>打开扩展管理页面</h4>
              <p style={{ fontSize: '0.85rem', color: 'var(--text-secondary)' }}>在基于 Chromium 的浏览器（如 Chrome 或 Edge）中，访问 <code style={{ background: 'rgba(0,0,0,0.3)', padding: '0.2rem 0.4rem', borderRadius: '4px' }}>chrome://extensions</code> 或通过菜单进入扩展程序。</p>
            </div>
          </div>
          
          <div style={{ display: 'flex', gap: '1rem' }}>
            <div style={{ width: '32px', height: '32px', borderRadius: '50%', background: 'rgba(16, 185, 129, 0.2)', color: '#10b981', display: 'flex', alignItems: 'center', justifyContent: 'center', flexShrink: 0, fontWeight: 'bold' }}>2</div>
            <div>
              <h4 style={{ marginBottom: '0.3rem' }}>开启“开发者模式”</h4>
              <p style={{ fontSize: '0.85rem', color: 'var(--text-secondary)' }}>在扩展页面右上角，找到并打开<strong>“开发者模式” (Developer mode)</strong> 开关。</p>
            </div>
          </div>
          
          <div style={{ display: 'flex', gap: '1rem' }}>
            <div style={{ width: '32px', height: '32px', borderRadius: '50%', background: 'rgba(16, 185, 129, 0.2)', color: '#10b981', display: 'flex', alignItems: 'center', justifyContent: 'center', flexShrink: 0, fontWeight: 'bold' }}>3</div>
            <div>
              <h4 style={{ marginBottom: '0.3rem' }}>拖拽安装</h4>
              <p style={{ fontSize: '0.85rem', color: 'var(--text-secondary)' }}>将刚刚弹出的名为 <code style={{ background: 'rgba(0,0,0,0.3)', padding: '0.2rem 0.4rem', borderRadius: '4px' }}>LocalPass-Extension</code> 的文件夹，直接拖入浏览器的扩展页面中即可完成安装。</p>
            </div>
          </div>
        </div>
      </div>
    </div>
  );
};

export default ExtensionView;
