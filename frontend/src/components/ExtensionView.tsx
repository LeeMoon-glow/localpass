import { useEffect, useState } from 'react';
import { DetectBrowsers, ExportExtension, GetExtensionTokenMasked, GetExtensionClientInfo, RotateExtensionToken, CopyExtensionToken } from '../../wailsjs/go/main/App';
import { Icon } from './icons';
import { Dialog, useToast } from './ui';
import { t as tr } from '../i18n';

type ClientInfo = { version: string; seenAt: number; current: string; outdated: boolean };

export default function ExtensionView() {
  const toast = useToast();
  const [browsers, setBrowsers] = useState<string[]>([]);
  const [dest, setDest] = useState('');
  const [loading, setLoading] = useState(false);
  const [token, setToken] = useState('');
  const [rotateOpen, setRotateOpen] = useState(false);
  const [rotating, setRotating] = useState(false);
  const [copying, setCopying] = useState(false);
  const [client, setClient] = useState<ClientInfo | null>(null);

  useEffect(() => {
    DetectBrowsers().then((b) => setBrowsers(b || [])).catch(() => {});
    GetExtensionTokenMasked().then((t) => setToken(t || '')).catch(() => {});
    GetExtensionClientInfo().then((c) => setClient(c as ClientInfo)).catch(() => {});
  }, []);

  // 令牌完整值只在主进程里：这里只让后端写剪贴板，界面拿不到明文，
  // 也就没法被截图或 devtools 翻出来抄走。
  const copyToken = async () => {
    if (!token) return;
    setCopying(true);
    try {
      const ttl = await CopyExtensionToken();
      const sec = Number(ttl) > 0 ? Number(ttl) : 60;
      toast(tr('令牌已复制，{n} 秒后自动清空剪贴板', { n: sec }), 'success');
    } catch (err) {
      toast(tr("复制失败：") + String(err), 'error');
    } finally {
      setCopying(false);
    }
  };

  const rotateToken = async () => {
    setRotating(true);
    try {
      const t = await RotateExtensionToken();
      setToken(t || '');
      setRotateOpen(false);
      toast(tr("已生成新令牌，旧令牌立即失效，请复制后到插件里更新"), 'success');
    } catch (err) {
      toast(tr("生成失败：") + String(err), 'error');
    } finally {
      setRotating(false);
    }
  };

  const exportExt = async () => {
    setLoading(true);
    try {
      const dir = await ExportExtension();
      setDest(dir);
      toast(tr("插件已提取到下载目录"), 'success');
    } catch (err) {
      toast(tr("导出失败：") + String(err), 'error');
    } finally {
      setLoading(false);
    }
  };

  return (
    <div className="page">
      <div className="page-inner">
        <div className="page-head">
          <div>
            <h1>{tr("浏览器插件")}</h1>
            <p className="page-desc">{tr("在浏览器中自动填充密码、保存新账号，并接管 Passkey。插件通过本机 127.0.0.1 与桌面端通信。")}</p>
          </div>
        </div>

        <section className="card">
          <div className="card-head">
            <div className="ico"><Icon name="key" size={15} /></div>
            <div>
              <h3>{tr("配对令牌")}</h3>
              <p>{tr("插件读取凭据必须带这枚令牌。只监听本机端口挡不住同机程序和网页，令牌才是准入门槛。")}</p>
            </div>
          </div>

          <div className="kv">
            <span className="kv-label">{tr("令牌")}</span>
            <span className="kv-value" style={{ fontFamily: 'var(--mono)', fontSize: 12, wordBreak: 'break-all' }}>
              {token || tr("（生成中…）")}
            </span>
          </div>

          <div className="kv">
            <span className="kv-label">{tr("浏览器接入")}</span>
            <span className="kv-value">
              {!client || !client.version ? (
                <span style={{ color: '#64748b' }}>{tr("尚未接入（在浏览器里打开一次插件弹窗即可）")}</span>
              ) : client.outdated ? (
                <span style={{ color: '#dc2626' }}>
                  v{client.version} {tr("— 浏览器里加载的还是旧副本，请在 chrome://extensions 点「重新加载」 （应为 v")}{client.current}）
                </span>
              ) : (
                <span style={{ color: '#15803d' }}>v{client.version}{tr("（与桌面端一致）")}</span>
              )}
            </span>
          </div>

          <div className="card-actions">
            <button className="btn btn-primary btn-sm" onClick={copyToken} disabled={!token || copying}>
              <Icon name="copy" size={13} />{copying ? tr("正在复制…") : tr("复制到剪贴板")}
            </button>
            <button className="btn btn-ghost btn-sm" onClick={() => setRotateOpen(true)}>
              <Icon name="refresh" size={13} />{tr("重新生成")}
            </button>
          </div>

          <div className="alert alert-info" style={{ marginTop: 12 }}>
            <Icon name="info" size={14} />
            <div>
              {tr("令牌只以脱敏形式展示（前 4 位 + 后 4 位），完整值不会进入界面，也无法被截图或复制走： 点「复制到剪贴板」后直接去插件弹窗粘贴即可，剪贴板里的令牌会在 60 秒后自动清空。 插件弹窗已配对后只显示「已配对」，同样不回显令牌。重新生成后旧令牌立即失效，插件需要重新配对。")}
            </div>
          </div>
        </section>

        <section className="card">
          <div className="card-head">
            <div className="ico"><Icon name="import" size={15} /></div>
            <div>
              <h3>{tr("第一步：提取插件")}</h3>
              <p>{tr("将扩展解压到「下载」文件夹并自动打开目录。已存在则覆盖更新，版本随桌面端。")}</p>
            </div>
          </div>

          {browsers.length > 0 && (
            <div className="kv">
              <span className="kv-label">{tr("已检测到")}</span>
              <span className="kv-value" style={{ display: 'flex', gap: 6, flexWrap: 'wrap' }}>
                {browsers.map((b) => <span key={b} className="tag">{b}</span>)}
              </span>
            </div>
          )}

          <div className="card-actions">
            <button className="btn btn-primary btn-sm" onClick={exportExt} disabled={loading}>
              <Icon name="import" size={13} />
              {loading ? tr("正在提取…") : tr("提取并打开插件目录")}
            </button>
          </div>

          {dest && (
            <div className="alert alert-success" style={{ marginTop: 12 }}>
              <Icon name="check" size={14} />
              <div><b>{tr("已提取")}</b><span style={{ fontFamily: 'var(--mono)', fontSize: 11.5 }}>{dest}</span></div>
            </div>
          )}
        </section>

        <section className="card">
          <div className="card-head">
            <div className="ico"><Icon name="puzzle" size={15} /></div>
            <div>
              <h3>{tr("第二步：加载到浏览器")}</h3>
              <p>{tr("未上架扩展商店，需要通过「开发者模式」手动加载。")}</p>
            </div>
          </div>

          <div className="steps">
            <div className="step">
              <div className="step-n">1</div>
              <div>
                <h4>{tr("打开扩展管理页面")}</h4>
                <p>{tr("在 Chrome / Edge 中访问")} <code>chrome://extensions</code>{tr("，或从菜单进入扩展程序。")}</p>
              </div>
            </div>
            <div className="step">
              <div className="step-n">2</div>
              <div>
                <h4>{tr("开启开发者模式")}</h4>
                <p>{tr("打开页面右上角的「开发者模式」开关。")}</p>
              </div>
            </div>
            <div className="step">
              <div className="step-n">3</div>
              <div>
                <h4>{tr("加载已解压的扩展")}</h4>
                <p>{tr("点击「加载已解压的扩展程序」，选择刚导出的")} <code>LocalPass-Extension</code> {tr("文件夹。")}</p>
              </div>
            </div>
          </div>

          <div className="alert alert-info" style={{ marginTop: 16 }}>
            <Icon name="info" size={14} />
            <div>{tr("保持桌面端已解锁，插件才能读取凭据；关闭「启用 LocalPass」开关可随时停用自动填充。")}</div>
          </div>
        </section>
      </div>

      <Dialog
        open={rotateOpen}
        title={tr("重新生成配对令牌？")}
        description={tr("生成后旧令牌立即失效，浏览器插件会读不到凭据，直到你在插件弹窗里填入新令牌。")}
        confirmText={tr("重新生成")}
        danger
        busy={rotating}
        onCancel={() => setRotateOpen(false)}
        onConfirm={rotateToken}
      />
    </div>
  );
}
