import { useEffect, useState } from 'react';
import { GetAuditLogs, ClearAuditLogs, GetEnableAuditLog } from '../../wailsjs/go/main/App';
import { core } from '../../wailsjs/go/models';

export default function AuditLogView() {
  const [logs, setLogs] = useState<core.AuditLog[]>([]);
  const [enabled, setEnabled] = useState(false);
  const [showConfirm, setShowConfirm] = useState(false);

  const fetchLogs = async () => {
    const data = await GetAuditLogs();
    setLogs(data || []);
  };

  useEffect(() => {
    GetEnableAuditLog().then(setEnabled);
    fetchLogs();
  }, []);

  const handleClear = () => {
    setShowConfirm(true);
  };

  const confirmClear = async () => {
    await ClearAuditLogs();
    fetchLogs();
    setShowConfirm(false);
  };

  const getStatusColor = (status: string) => {
    if (status === 'SUCCESS') return '#10b981'; // Green
    if (status === 'FAILED') return '#ef4444'; // Red
    return '#9ca3af';
  };

  const getTypeIcon = (type: string) => {
    if (type === 'AUTH') return '🔐';
    if (type === 'VAULT') return '🗄️';
    if (type === 'EXTENSION') return '🧩';
    return '📝';
  };

  return (
    <div style={{ height: '100%', display: 'flex', flexDirection: 'column', padding: '2rem', boxSizing: 'border-box' }}>
      <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', marginBottom: '1.5rem' }}>
        <div>
          <h2 style={{ margin: 0, fontSize: '1.5rem', fontWeight: 600 }}>操作日志</h2>
          <p style={{ margin: '4px 0 0', fontSize: '13px', color: '#9ca3af' }}>
            {enabled ? '🔴 日志记录已开启' : '⚪ 日志记录未开启'}
          </p>
        </div>
        <div style={{ display: 'flex', gap: '1rem' }}>
          <button 
            onClick={fetchLogs}
            style={{ padding: '0.5rem 1rem', background: 'rgba(255,255,255,0.1)', border: 'none', borderRadius: '6px', color: 'white', cursor: 'pointer' }}
          >
            🔄 刷新
          </button>
          <button 
            onClick={handleClear}
            style={{ padding: '0.5rem 1rem', background: 'rgba(239, 68, 68, 0.2)', border: '1px solid rgba(239, 68, 68, 0.4)', borderRadius: '6px', color: '#fca5a5', cursor: 'pointer' }}
          >
            🗑️ 清空日志
          </button>
        </div>
      </div>

      <div style={{ flex: 1, overflow: 'auto', background: 'rgba(30,30,36,0.5)', border: '1px solid rgba(255,255,255,0.05)', borderRadius: '12px' }}>
        <table style={{ width: '100%', borderCollapse: 'collapse', fontSize: '13px', textAlign: 'left' }}>
          <thead style={{ background: 'rgba(0,0,0,0.2)', position: 'sticky', top: 0 }}>
            <tr>
              <th style={{ padding: '12px 16px', fontWeight: 500, color: '#9ca3af', borderBottom: '1px solid rgba(255,255,255,0.05)' }}>时间</th>
              <th style={{ padding: '12px 16px', fontWeight: 500, color: '#9ca3af', borderBottom: '1px solid rgba(255,255,255,0.05)' }}>模块</th>
              <th style={{ padding: '12px 16px', fontWeight: 500, color: '#9ca3af', borderBottom: '1px solid rgba(255,255,255,0.05)' }}>操作</th>
              <th style={{ padding: '12px 16px', fontWeight: 500, color: '#9ca3af', borderBottom: '1px solid rgba(255,255,255,0.05)' }}>对象</th>
              <th style={{ padding: '12px 16px', fontWeight: 500, color: '#9ca3af', borderBottom: '1px solid rgba(255,255,255,0.05)' }}>状态</th>
              <th style={{ padding: '12px 16px', fontWeight: 500, color: '#9ca3af', borderBottom: '1px solid rgba(255,255,255,0.05)' }}>详情</th>
            </tr>
          </thead>
          <tbody>
            {logs.length === 0 ? (
              <tr>
                <td colSpan={6} style={{ padding: '3rem', textAlign: 'center', color: '#6b7280' }}>
                  暂无日志记录
                </td>
              </tr>
            ) : (
              logs.map((log) => (
                <tr key={log.id} style={{ borderBottom: '1px solid rgba(255,255,255,0.02)' }}>
                  <td style={{ padding: '12px 16px', whiteSpace: 'nowrap' }}>
                    {new Date(log.timestamp).toLocaleString()}
                  </td>
                  <td style={{ padding: '12px 16px', whiteSpace: 'nowrap' }}>
                    {getTypeIcon(log.type)} {log.type}
                  </td>
                  <td style={{ padding: '12px 16px' }}>{log.action}</td>
                  <td style={{ padding: '12px 16px', fontFamily: 'monospace', color: '#93c5fd' }}>{log.target}</td>
                  <td style={{ padding: '12px 16px' }}>
                    <span style={{ 
                      padding: '2px 8px', 
                      borderRadius: '12px', 
                      fontSize: '11px',
                      fontWeight: 600,
                      background: `${getStatusColor(log.status)}20`,
                      color: getStatusColor(log.status),
                      border: `1px solid ${getStatusColor(log.status)}40`
                    }}>
                      {log.status}
                    </span>
                  </td>
                  <td style={{ padding: '12px 16px', color: '#ef4444' }}>{log.reason || '-'}</td>
                </tr>
              ))
            )}
          </tbody>
        </table>
      </div>

      {showConfirm && (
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
            <h3 style={{ margin: '0 0 1rem 0' }}>确认清空</h3>
            <p style={{ margin: '0 0 1.5rem 0', color: '#cbd5e1' }}>确定要清空所有操作日志吗？此操作无法撤销。</p>
            <div style={{ display: 'flex', gap: '1rem', justifyContent: 'center' }}>
              <button 
                onClick={() => setShowConfirm(false)}
                style={{ padding: '0.5rem 1rem', background: 'rgba(255,255,255,0.1)', border: 'none', borderRadius: '6px', color: 'white', cursor: 'pointer' }}
              >
                取消
              </button>
              <button 
                onClick={confirmClear}
                style={{ padding: '0.5rem 1rem', background: 'rgba(239, 68, 68, 0.8)', border: 'none', borderRadius: '6px', color: 'white', cursor: 'pointer' }}
              >
                清空
              </button>
            </div>
          </div>
        </div>
      )}
    </div>
  );
}
