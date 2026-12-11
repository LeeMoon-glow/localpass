import { useRef, useState } from 'react';
import { ImportCSV, ImportArchive, ExportCSV } from '../../wailsjs/go/main/App';
import { Icon } from './icons';
import { useToast } from './ui';
import { t as tr } from '../i18n';

interface ImportResult {
  total: number;
  imported: number;
  skipped: number;
  errors: string[];
}

type Status = 'idle' | 'password' | 'loading' | 'done' | 'error';

export default function ImportView({ onImported }: { onImported?: () => void }) {
  const toast = useToast();
  const [dragOver, setDragOver] = useState(false);
  const [status, setStatus] = useState<Status>('idle');
  const [result, setResult] = useState<ImportResult | null>(null);
  const [errorMsg, setErrorMsg] = useState('');
  const [pendingFile, setPendingFile] = useState<File | null>(null);
  const [archivePw, setArchivePw] = useState('');
  const [exportPw, setExportPw] = useState('');
  const [exporting, setExporting] = useState(false);
  const inputRef = useRef<HTMLInputElement>(null);

  const processFile = async (file: File) => {
    const isArchive = /\.(zip|7z)$/i.test(file.name);
    const isCsv = /\.csv$/i.test(file.name);
    if (!isCsv && !isArchive) {
      setErrorMsg(tr("仅支持 .csv、.zip、.7z 格式"));
      setStatus('error');
      return;
    }
    if (isArchive) {
      setPendingFile(file);
      setArchivePw('');
      setStatus('password');
      return;
    }
    setStatus('loading');
    setResult(null);
    setErrorMsg('');
    try {
      const text = await file.text();
      const res = await ImportCSV(text) as ImportResult;
      setResult(res);
      setStatus('done');
      onImported?.();
    } catch (err) {
      setErrorMsg(String(err));
      setStatus('error');
    }
  };

  const submitArchive = () => {
    if (!pendingFile) return;
    setStatus('loading');
    setResult(null);
    const reader = new FileReader();
    reader.onload = async (e) => {
      try {
        const res = await ImportArchive(pendingFile.name, e.target?.result as string, archivePw) as ImportResult;
        setResult(res);
        setStatus('done');
        onImported?.();
      } catch (err) {
        setErrorMsg(String(err));
        setStatus('error');
      } finally {
        setPendingFile(null);
      }
    };
    reader.onerror = () => { setErrorMsg(tr("文件读取失败")); setStatus('error'); };
    reader.readAsDataURL(pendingFile);
  };

  const reset = () => {
    setStatus('idle');
    setResult(null);
    setErrorMsg('');
    setPendingFile(null);
    setArchivePw('');
    if (inputRef.current) inputRef.current.value = '';
  };

  const doExport = async () => {
    if (!exportPw) { toast(tr("请输入主密码"), 'error'); return; }
    setExporting(true);
    try {
      const csv = await ExportCSV(exportPw);
      const blob = new Blob([csv], { type: 'text/csv;charset=utf-8;' });
      const url = URL.createObjectURL(blob);
      const a = document.createElement('a');
      a.href = url;
      a.download = 'localpass_export.csv';
      document.body.appendChild(a);
      a.click();
      a.remove();
      URL.revokeObjectURL(url);
      setExportPw('');
      toast(tr("已导出 CSV，请妥善保管"), 'success');
    } catch (err) {
      toast(tr("导出失败：") + String(err), 'error');
    } finally {
      setExporting(false);
    }
  };

  return (
    <div className="page">
      <div className="page-inner">
        <div className="page-head">
          <div>
            <h1>{tr("导入与导出")}</h1>
            <p className="page-desc">{tr("从浏览器或其它密码管理器迁移数据；导出的明文 CSV 请谨慎保管。")}</p>
          </div>
        </div>

        {status === 'idle' && (
          <>
            <div
              className={`drop-zone ${dragOver ? 'drag-over' : ''}`}
              onDragOver={(e) => { e.preventDefault(); setDragOver(true); }}
              onDragLeave={() => setDragOver(false)}
              onDrop={(e) => {
                e.preventDefault();
                setDragOver(false);
                const f = e.dataTransfer.files[0];
                if (f) processFile(f);
              }}
              onClick={() => inputRef.current?.click()}
            >
              <div className="drop-icon" style={{ margin: '0 auto' }}>
                <Icon name="import" size={26} />
              </div>
              <div className="drop-title">{dragOver ? tr("松开以导入") : tr("拖入 CSV / ZIP / 7Z 文件")}</div>
              <div className="drop-subtitle">{tr("或点击此区域选择文件")}</div>
              <input
                ref={inputRef}
                type="file"
                accept=".csv,.zip,.7z"
                style={{ display: 'none' }}
                onChange={(e) => { const f = e.target.files?.[0]; if (f) processFile(f); }}
              />
            </div>

            <section className="card" style={{ marginTop: 12 }}>
              <div className="card-head">
                <div className="ico"><Icon name="info" size={15} /></div>
                <div>
                  <h3>{tr("从哪里导出 CSV？")}</h3>
                  <p>{tr("导入时会自动识别 Chrome / Edge / Firefox / Bitwarden / 1Password 的列格式。")}</p>
                </div>
              </div>
              <div className="kv"><span className="kv-label">Chrome / Edge</span><span className="kv-value">{tr("设置 → 自动填充 → 密码管理器 → 导出密码")}</span></div>
              <div className="kv"><span className="kv-label">Firefox</span><span className="kv-value">{tr("about:logins → 右上角菜单 → 导出密码")}</span></div>
              <div className="kv"><span className="kv-label">Bitwarden</span><span className="kv-value">{tr("设置 → 工具 → 导出密码库 → 格式选 .csv")}</span></div>
              <div className="kv"><span className="kv-label">1Password</span><span className="kv-value">{tr("文件 → 导出 → 当前保险库 → CSV")}</span></div>
              <div className="alert alert-info" style={{ marginTop: 12 }}>
                <Icon name="shield" size={14} />
                <div>{tr("CSV 读取后立刻加密写入本地密码库，原文件不会被复制或保留。")}</div>
              </div>
            </section>

            <section className="card">
              <div className="card-head">
                <div className="ico"><Icon name="upload" size={15} /></div>
                <div>
                  <h3>{tr("导出为 CSV")}</h3>
                  <p>{tr("明文导出，任何拿到文件的人都能读取其中的密码。")}</p>
                </div>
              </div>
              <div className="form-row">
                <label htmlFor="ex-pw">{tr("输入主密码以确认")}</label>
                <div style={{ display: 'flex', gap: 8 }}>
                  <input
                    id="ex-pw"
                    className="input"
                    type="password"
                    placeholder={tr("主密码")}
                    value={exportPw}
                    onChange={(e) => setExportPw(e.target.value)}
                    onKeyDown={(e) => { if (e.key === 'Enter') doExport(); }}
                  />
                  <button className="btn btn-secondary btn-sm" onClick={doExport} disabled={exporting} style={{ flex: 'none', height: 34 }}>
                    {exporting ? tr("导出中…") : tr("导出")}
                  </button>
                </div>
              </div>
            </section>
          </>
        )}

        {status === 'password' && (
          <section className="card">
            <div className="card-head">
              <div className="ico"><Icon name="lock" size={15} /></div>
              <div>
                <h3>{tr("压缩包密码")}</h3>
                <p>{tr("正在导入")} {pendingFile?.name}{tr("。若文件没有密码，直接继续即可。")}</p>
              </div>
            </div>
            <div className="form-row">
              <label htmlFor="zip-pw">{tr("解压密码")}</label>
              <input
                id="zip-pw"
                className="input"
                type="password"
                placeholder={tr("无密码可留空")}
                value={archivePw}
                autoFocus
                onChange={(e) => setArchivePw(e.target.value)}
                onKeyDown={(e) => { if (e.key === 'Enter') submitArchive(); }}
              />
            </div>
            <div className="card-actions">
              <button className="btn btn-primary btn-sm" onClick={submitArchive}>{tr("继续导入")}</button>
              <button className="btn btn-ghost btn-sm" onClick={reset}>{tr("取消")}</button>
            </div>
          </section>
        )}

        {status === 'loading' && (
          <section className="card">
            <div className="blocking" style={{ height: 'auto', padding: '40px 16px' }}>
              <div className="spinner" />
              <h3>{tr("正在解析并加密导入…")}</h3>
              <p>{tr("大文件可能需要几秒。")}</p>
            </div>
          </section>
        )}

        {status === 'done' && result && (
          <section className="card">
            <div className="card-head">
              <div className="ico" style={{ background: 'var(--success-soft)', color: 'var(--success)' }}>
                <Icon name="check" size={15} />
              </div>
              <div>
                <h3>{tr("导入完成")}</h3>
                <p>{tr("数据已加密写入本地密码库。")}</p>
              </div>
            </div>

            <div className="stats">
              <div className="stat"><span className="stat-num">{result.total}</span><span className="stat-label">{tr("总记录")}</span></div>
              <div className="stat ok"><span className="stat-num">{result.imported}</span><span className="stat-label">{tr("成功导入")}</span></div>
              <div className="stat warn"><span className="stat-num">{result.skipped}</span><span className="stat-label">{tr("已跳过")}</span></div>
            </div>

            {result.errors?.length > 0 && (
              <details>
                <summary style={{ fontSize: 12, color: 'var(--text-3)', cursor: 'pointer' }}>
                  {tr("查看跳过的条目（")}{result.errors.length}）
                </summary>
                <ul style={{ margin: '8px 0 0 18px', fontSize: 12, color: 'var(--text-3)', lineHeight: 1.7 }}>
                  {result.errors.map((e, i) => <li key={i}>{e}</li>)}
                </ul>
              </details>
            )}

            <div className="card-actions">
              <button className="btn btn-primary btn-sm" onClick={reset}>{tr("继续导入")}</button>
            </div>
          </section>
        )}

        {status === 'error' && (
          <section className="card">
            <div className="card-head">
              <div className="ico" style={{ background: 'var(--danger-soft)', color: 'var(--danger)' }}>
                <Icon name="alert" size={15} />
              </div>
              <div>
                <h3>{tr("导入失败")}</h3>
                <p>{errorMsg}</p>
              </div>
            </div>
            <div className="card-actions">
              <button className="btn btn-secondary btn-sm" onClick={reset}>{tr("重试")}</button>
            </div>
          </section>
        )}
      </div>
    </div>
  );
}
