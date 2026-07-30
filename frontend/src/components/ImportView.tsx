import { useState, useRef } from 'react';
import { ImportCSV } from '../../wailsjs/go/main/App';
import './ImportView.css';

interface ImportResult {
  total: number;
  imported: number;
  skipped: number;
  errors: string[];
}

export default function ImportView() {
  const [dragOver, setDragOver] = useState(false);
  const [status, setStatus] = useState<'idle' | 'loading' | 'done' | 'error'>('idle');
  const [result, setResult] = useState<ImportResult | null>(null);
  const [errorMsg, setErrorMsg] = useState('');
  const fileInputRef = useRef<HTMLInputElement>(null);

  const processFile = async (file: File) => {
    if (!file.name.endsWith('.csv')) {
      setErrorMsg('仅支持 .csv 格式的文件。');
      setStatus('error');
      return;
    }

    setStatus('loading');
    setResult(null);
    setErrorMsg('');

    const text = await file.text();

    try {
      const res = await ImportCSV(text) as ImportResult;
      setResult(res);
      setStatus('done');
    } catch (err) {
      setErrorMsg(String(err));
      setStatus('error');
    }
  };

  const handleDrop = (e: React.DragEvent<HTMLDivElement>) => {
    e.preventDefault();
    setDragOver(false);
    const file = e.dataTransfer.files[0];
    if (file) processFile(file);
  };

  const handleFileChange = (e: React.ChangeEvent<HTMLInputElement>) => {
    const file = e.target.files?.[0];
    if (file) processFile(file);
  };

  const reset = () => {
    setStatus('idle');
    setResult(null);
    setErrorMsg('');
    if (fileInputRef.current) fileInputRef.current.value = '';
  };

  return (
    <div className="view-container">
      <div className="view-header">
        <h2 style={{ fontSize: '1.5rem', fontWeight: 600 }}>导入密码</h2>
      </div>

      <div className="import-layout">
        {/* Left: Instructions */}
        <div className="import-guide glass-panel">
          <h3>📋 支持的导出格式</h3>
          <p className="guide-desc">在您的浏览器中，将密码导出为 CSV 文件，然后直接将文件拖入右侧区域即可完成导入。</p>

          <div className="browser-list">
            <div className="browser-item">
              <span className="browser-icon">🌐</span>
              <div>
                <div className="browser-name">Google Chrome / Edge</div>
                <div className="browser-path">设置 → 自动填充 → 密码管理器 → ⚙️ → 导出密码</div>
              </div>
            </div>
            <div className="browser-item">
              <span className="browser-icon">🦊</span>
              <div>
                <div className="browser-name">Mozilla Firefox</div>
                <div className="browser-path">about:logins → 右上角菜单 → 导出密码</div>
              </div>
            </div>
            <div className="browser-item">
              <span className="browser-icon">🔒</span>
              <div>
                <div className="browser-name">Bitwarden</div>
                <div className="browser-path">设置 → 工具 → 导出密码库 → 格式选 .csv</div>
              </div>
            </div>
            <div className="browser-item">
              <span className="browser-icon">🔑</span>
              <div>
                <div className="browser-name">1Password</div>
                <div className="browser-path">文件 → 导出 → 当前保险库 → CSV</div>
              </div>
            </div>
          </div>

          <div className="security-notice">
            🛡️ <strong>安全说明：</strong>CSV 文件读取完毕后，数据会立刻通过 AES-256-GCM 加密写入本地，原始文件不会被复制或保留。
          </div>
        </div>

        {/* Right: Drop zone */}
        <div className="import-action">
          {status === 'idle' && (
            <div
              className={`drop-zone glass-panel ${dragOver ? 'drag-over' : ''}`}
              onDragOver={e => { e.preventDefault(); setDragOver(true); }}
              onDragLeave={() => setDragOver(false)}
              onDrop={handleDrop}
              onClick={() => fileInputRef.current?.click()}
            >
              <div className="drop-icon">{dragOver ? '📂' : '📥'}</div>
              <p className="drop-title">{dragOver ? '松开以导入' : '拖入 CSV 文件'}</p>
              <p className="drop-subtitle">或点击此区域手动选择文件</p>
              <input
                ref={fileInputRef}
                type="file"
                accept=".csv"
                style={{ display: 'none' }}
                onChange={handleFileChange}
              />
            </div>
          )}

          {status === 'loading' && (
            <div className="status-panel glass-panel">
              <div className="spinner" />
              <p>正在解析并加密导入中...</p>
            </div>
          )}

          {status === 'done' && result && (
            <div className="status-panel glass-panel done">
              <div className="result-icon">✅</div>
              <h3>导入完成！</h3>
              <div className="result-stats">
                <div className="stat-item">
                  <span className="stat-num">{result.total}</span>
                  <span className="stat-label">总记录</span>
                </div>
                <div className="stat-item success">
                  <span className="stat-num">{result.imported}</span>
                  <span className="stat-label">成功导入</span>
                </div>
                <div className="stat-item warning">
                  <span className="stat-num">{result.skipped}</span>
                  <span className="stat-label">已跳过</span>
                </div>
              </div>

              {result.errors && result.errors.length > 0 && (
                <details className="error-detail">
                  <summary>查看跳过的条目 ({result.errors.length})</summary>
                  <ul>
                    {result.errors.map((e, i) => <li key={i}>{e}</li>)}
                  </ul>
                </details>
              )}

              <button className="primary-btn" onClick={reset} style={{ marginTop: '1.5rem' }}>
                继续导入更多文件
              </button>
            </div>
          )}

          {status === 'error' && (
            <div className="status-panel glass-panel error">
              <div className="result-icon">❌</div>
              <h3>导入失败</h3>
              <p className="error-text">{errorMsg}</p>
              <button className="primary-btn" onClick={reset} style={{ marginTop: '1rem' }}>重试</button>
            </div>
          )}
        </div>
      </div>
    </div>
  );
}
