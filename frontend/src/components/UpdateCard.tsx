import { useCallback, useEffect, useState } from 'react';
import { EventsOn } from '../../wailsjs/runtime';
import { CheckForUpdate, DownloadUpdate, GetUpdateInfo } from '../../wailsjs/go/main/App';
import type { core } from '../../wailsjs/go/models';
import { Icon } from './icons';
import { useToast } from './ui';
import { t as tr } from '../i18n';

const RELEASES_URL = 'https://github.com/LeeMoon-glow/localpass/releases';

function openExternal(url: string) {
  const w = window as unknown as { runtime?: { BrowserOpenURL?: (u: string) => void } };
  if (w.runtime?.BrowserOpenURL) w.runtime.BrowserOpenURL(url);
}

/**
 * 软件更新卡片：查询 GitHub Releases 的最新版本，有新版本时给出下载入口。
 *
 * 不做静默自更新——安装包下载完成后唤起系统安装流程，装不装、何时重启由用户决定。
 */
export default function UpdateCard() {
  const toast = useToast();
  const [info, setInfo] = useState<core.UpdateInfo | null>(null);
  const [checking, setChecking] = useState(false);
  const [downloading, setDownloading] = useState(false);
  // 安装包体积不小，慢网要几分钟：显示百分比，避免长按着转圈
  const [pct, setPct] = useState<number | null>(null);

  // 进入设置页先取一次（Go 侧有 10 分钟缓存，不会反复打网络）
  useEffect(() => {
    GetUpdateInfo()
      .then((i) => setInfo(i))
      .catch(() => {});
  }, []);

  useEffect(() => {
    const off = EventsOn('update:progress', (p: { received: number; total: number }) => {
      if (!p?.total) return;
      setPct(Math.min(100, Math.round((p.received / p.total) * 100)));
    });
    return () => {
      if (typeof off === 'function') off();
    };
  }, []);

  const check = useCallback(
    async (force: boolean) => {
      setChecking(true);
      try {
        const i = await CheckForUpdate(force);
        setInfo(i);
        if (i.disabled) toast(tr('更新检查已关闭（LOCALPASS_NO_UPDATE_CHECK）'), 'info');
        else if (i.error) toast(i.error, 'error');
        else if (i.hasUpdate) toast(tr('发现新版本 {v}', { v: i.latest }), 'success');
        else toast(tr('已是最新版本'), 'success');
      } catch (e) {
        toast(String(e), 'error');
      } finally {
        setChecking(false);
      }
    },
    [toast]
  );

  const download = useCallback(async () => {
    setDownloading(true);
    setPct(null);
    try {
      const out = await DownloadUpdate();
      toast(
        out.verified
          ? tr('已下载并校验 {name}，正在打开安装程序', { name: out.assetName })
          : tr('已下载 {name}（未校验），正在打开安装程序', { name: out.assetName }),
        'success'
      );
    } catch (e) {
      toast(String(e), 'error');
    } finally {
      setDownloading(false);
      setPct(null);
    }
  }, [toast]);

  const latest = info?.latest || '';
  const hasUpdate = !!info?.hasUpdate;

  return (
    <section className="card">
      <div className="card-head">
        <div className="ico">
          <Icon name="download" size={15} />
        </div>
        <div>
          <h3>{tr('软件更新')}</h3>
          <p>{tr('从 GitHub Releases 获取最新版本，发现新版本时提示你更新。')}</p>
        </div>
      </div>

      <div className="kv">
        <span className="kv-label">{tr('当前版本')}</span>
        <span className="kv-value">{info?.current || '—'}</span>
      </div>
      <div className="kv">
        <span className="kv-label">{tr('最新版本')}</span>
        <span className="kv-value">
          {info?.error ? tr('查询失败') : latest || '—'}
          {hasUpdate && (
            <span
              style={{
                marginLeft: 8,
                padding: '1px 7px',
                borderRadius: 999,
                fontSize: 11,
                background: 'rgba(34, 197, 94, .14)',
                color: 'rgb(22, 163, 74)',
              }}
            >
              {tr('有新版本')}
            </span>
          )}
        </span>
      </div>
      {info?.publishedAt && (
        <div className="kv">
          <span className="kv-label">{tr('发布时间')}</span>
          <span className="kv-value">{info.publishedAt.slice(0, 10)}</span>
        </div>
      )}
      {info?.error && (
        <p style={{ color: 'var(--text-3)', fontSize: 12, marginTop: 2 }}>{info.error}</p>
      )}

      <div className="card-actions">
        <button
          className="btn btn-secondary btn-sm"
          onClick={() => check(true)}
          disabled={checking || info?.disabled}
        >
          <Icon name="refresh" size={13} />
          {checking ? tr('检查中…') : tr('检查更新')}
        </button>
        {hasUpdate && (
          <button className="btn btn-primary btn-sm" onClick={download} disabled={downloading}>
            <Icon name="download" size={13} />
            {downloading
              ? pct === null
                ? tr('下载中…')
                : tr('下载中 {pct}%', { pct: String(pct) })
              : tr('下载并安装')}
          </button>
        )}
        <button className="btn btn-ghost btn-sm" onClick={() => openExternal(info?.pageUrl || RELEASES_URL)}>
          <Icon name="external" size={13} />
          {tr('查看发布说明')}
        </button>
      </div>
    </section>
  );
}
