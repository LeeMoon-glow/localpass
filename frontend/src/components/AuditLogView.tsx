import { useEffect, useState } from 'react';
import { GetAuditLogs, ClearAuditLogs, GetEnableAuditLog } from '../../wailsjs/go/main/App';
import { core } from '../../wailsjs/go/models';
import { Icon } from './icons';
import { Dialog, useToast } from './ui';
import { t as tr } from '../i18n';

const TYPE_CN: Record<string, string> = {
  AUTH: tr("认证"),
  VAULT: tr("密码库"),
  ITEM: tr("条目"),
  EXTENSION: tr("插件"),
  SYNC: tr("同步"),
  EXPORT: tr("导出"),
  IMPORT: tr("导入"),
};

function pad(n: number) {
  return n < 10 ? `0${n}` : String(n);
}

/** 固定格式，避免 toLocaleString 在不同系统下宽度不一致导致列错位 */
function fmtLogTime(ts?: number) {
  if (!ts) return '—';
  const d = new Date(ts);
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())} ${pad(d.getHours())}:${pad(d.getMinutes())}:${pad(d.getSeconds())}`;
}

export default function AuditLogView() {
  const toast = useToast();
  const [logs, setLogs] = useState<core.AuditLog[]>([]);
  const [enabled, setEnabled] = useState(false);
  const [confirmClear, setConfirmClear] = useState(false);
  const [clearing, setClearing] = useState(false);

  const fetchLogs = async () => {
    try {
      const data = await GetAuditLogs();
      setLogs(data || []);
    } catch {
      toast(tr("读取日志失败"), 'error');
    }
  };

  useEffect(() => {
    GetEnableAuditLog().then(setEnabled).catch(() => {});
    fetchLogs();
  }, []);

  const clearLogs = async () => {
    setClearing(true);
    try {
      await ClearAuditLogs();
      setConfirmClear(false);
      toast(tr("已清空操作日志"), 'success');
      await fetchLogs();
    } catch (err) {
      toast(tr("清空失败：") + String(err), 'error');
    } finally {
      setClearing(false);
    }
  };

  return (
    <div className="page">
      <div className="page-inner">
        <div className="page-head">
          <div>
            <h1>{tr("操作日志")}</h1>
            <p className="page-desc">
              {tr("记录认证、密码库与插件访问，最多保留 1000 条。 当前状态：")}<span className={`status-badge ${enabled ? 'ok' : ''}`}>{enabled ? tr("记录中") : tr("未开启")}</span>
            </p>
          </div>
          <div className="spacer" />
          <button className="btn btn-secondary btn-sm" onClick={fetchLogs}>
            <Icon name="refresh" size={13} />{tr("刷新")}
          </button>
          <button className="btn btn-ghost btn-sm" onClick={() => setConfirmClear(true)}>
            <Icon name="trash" size={13} />{tr("清空")}
          </button>
        </div>

        <section className="card" style={{ padding: 0, overflow: 'hidden' }}>
          {logs.length === 0 ? (
            <div className="blocking" style={{ height: 'auto', padding: '48px 16px' }}>
              <div className="blocking-ico"><Icon name="note" size={22} /></div>
              <h3>{tr("暂无日志")}</h3>
              <p>{enabled ? tr("还没有敏感操作记录。") : tr("在设置中开启「记录敏感操作」后，这里会出现审计记录。")}</p>
            </div>
          ) : (
            <div style={{ maxHeight: 'calc(100vh - 220px)', overflow: 'auto' }}>
              <table className="table">
                <thead>
                  <tr>
                    <th style={{ width: 150 }}>{tr("时间")}</th>
                    <th style={{ width: 76 }}>{tr("模块")}</th>
                    <th>{tr("操作")}</th>
                    <th>{tr("对象")}</th>
                    <th style={{ width: 80 }}>{tr("状态")}</th>
                    <th>{tr("详情")}</th>
                  </tr>
                </thead>
                <tbody>
                  {logs.map((log) => {
                    const st = (log.status || '').toUpperCase();
                    const ok = st === 'SUCCESS' || st === 'OK';
                    const bad = st === 'FAILED' || st === 'ERROR' || st === 'DENIED';
                    return (
                      <tr key={log.id}>
                        <td className="mono" style={{ whiteSpace: 'nowrap' }}>{fmtLogTime(log.timestamp)}</td>
                        <td>{TYPE_CN[(log.type || '').toUpperCase()] || log.type || '—'}</td>
                        <td style={{ color: 'var(--text)' }}>{log.action || '—'}</td>
                        <td className="mono">{log.target || '—'}</td>
                        <td>
                          <span className={`status-badge ${ok ? 'ok' : bad ? 'err' : ''}`}>
                            {ok ? tr("成功") : bad ? tr("失败") : (log.status || '—')}
                          </span>
                        </td>
                        <td style={{ color: log.reason ? 'var(--danger)' : 'var(--text-3)' }}>{log.reason || '—'}</td>
                      </tr>
                    );
                  })}
                </tbody>
              </table>
            </div>
          )}
        </section>
      </div>

      <Dialog
        open={confirmClear}
        title={tr("清空全部日志？")}
        description={tr("审计记录将被永久删除，无法恢复。密码库本身不受影响。")}
        confirmText={tr("清空")}
        danger
        busy={clearing}
        onCancel={() => setConfirmClear(false)}
        onConfirm={clearLogs}
      />
    </div>
  );
}
