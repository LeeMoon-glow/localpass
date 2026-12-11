import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import {
  GetLibrary,
  DeletePassword,
  UpdatePassword,
  RestoreDeleted,
  HardDeletePassword,
  PurgeLegacyPhantoms,
  ClearClipboard,
  RestoreVersion,
} from '../../wailsjs/go/main/App';
import { core } from '../../wailsjs/go/models';
import { Icon } from './icons';
import { Dialog, EmptyState, fmtDateShort, hasLoginPassword, hostOf, isWeakPassword, relativeTime, typeLabel, useToast } from './ui';
import type { SidebarCounts } from './Sidebar';
import ItemDetail from './ItemDetail';
import ItemDrawer from './ItemDrawer';
import PaneResizer from './PaneResizer';
import Favicon from './Favicon';
import { t as tr } from '../i18n';

type Chip = 'all' | 'totp' | 'weak' | 'passkey';

const TITLES: Record<string, string> = {
  all: tr("全部项目"),
  fav: tr("收藏"),
  recent: tr("最近使用"),
  trash: tr("回收站"),
  login: tr("登录"),
  passkey: tr("通行密钥"),
  note: tr("安全笔记"),
  card: tr("银行卡"),
  health: tr("安全体检"),
};

const CHIPS: Array<{ id: Chip; label: string }> = [
  { id: 'all', label: tr("全部") },
  { id: 'totp', label: tr("有 2FA") },
  { id: 'weak', label: tr("弱密码") },
  { id: 'passkey', label: tr("支持通行密钥") },
];

function isLogin(t?: string) {
  return !t || t === 'password' || t === 'login';
}

export default function LibraryView({
  view,
  dataVersion,
  onCounts,
  listWidth,
  onListWidth,
  detailOpen,
  onDetailOpen,
}: {
  view: string;
  dataVersion: number;
  onCounts: (c: SidebarCounts) => void;
  listWidth: number;
  onListWidth: (w: number) => void;
  detailOpen: boolean;
  onDetailOpen: (v: boolean) => void;
}) {
  const toast = useToast();
  const [items, setItems] = useState<core.PasswordItem[]>([]);
  const [deleted, setDeleted] = useState<core.PasswordItem[]>([]);
  /* 回收站里与「全部项目」重复的条目（历史遗留副本），用于提示 */
  const [twinIds, setTwinIds] = useState<string[]>([]);
  /* 回收站里 v1 迁移留下的占位墓碑：没有内容也恢复不了，可批量清理 */
  const [phantomIds, setPhantomIds] = useState<string[]>([]);
  const [loading, setLoading] = useState(true);
  const [selectedId, setSelectedId] = useState<string | null>(null);
  const [query, setQuery] = useState('');
  const [chip, setChip] = useState<Chip>('all');
  const [sort, setSort] = useState<'updated' | 'name'>('updated');
  const [drawerOpen, setDrawerOpen] = useState(false);
  const [drawerMode, setDrawerMode] = useState<'create' | 'edit'>('create');
  const [editing, setEditing] = useState<core.PasswordItem | null>(null);
  const [deleteTarget, setDeleteTarget] = useState<core.PasswordItem | null>(null);
  const [purgeTarget, setPurgeTarget] = useState<core.PasswordItem | null>(null);
  const [restoreVer, setRestoreVer] = useState<number | null>(null);
  const [purgePhantomsOpen, setPurgePhantomsOpen] = useState(false);
  const [busy, setBusy] = useState(false);

  const searchRef = useRef<HTMLInputElement>(null);
  const clipboardTimer = useRef<number | null>(null);
  const listRef = useRef<HTMLDivElement>(null);

  const isTrash = view === 'trash';

  const loadSeq = useRef(0);

  const load = useCallback(async () => {
    const seq = ++loadSeq.current;
    try {
      /* 一次拿全「全部项目 + 回收站」：分成两个请求的话，中间插进一次删除/恢复/同步，
         就会出现同一条目既在全部项目里、又在回收站里。 */
      const snap = await GetLibrary();
      // 外部变更与用户操作可能并发触发重载：只认最后一次，避免旧结果后到覆盖新数据。
      if (seq !== loadSeq.current) return;
      setItems(snap.items || []);
      setDeleted(snap.deleted || []);
      setTwinIds(snap.twinIds || []);
      setPhantomIds(snap.phantomIds || []);
    } catch (err) {
      console.error('加载密码库失败', err);
    } finally {
      if (seq === loadSeq.current) setLoading(false);
    }
  }, []);

  /* dataVersion：外部写入/同步后重载；view：切换栏目时重载，
     不然列表可能停在很久以前的快照上（比如别处刚同步回来一条）。 */
  useEffect(() => { load(); }, [load, dataVersion, view]);

  useEffect(() => {
    onCounts({
      all: items.length,
      fav: items.filter((i) => i.isFavorite).length,
      trash: deleted.length,
      weak: items.filter(isWeakPassword).length,
    });
  }, [items, deleted, onCounts]);

  /* ------------------------------ 派生数据 ------------------------------ */

  const passwordUse = useMemo(() => {
    const map = new Map<string, number>();
    items.forEach((i) => {
      if (i.password) map.set(i.password, (map.get(i.password) || 0) + 1);
    });
    return map;
  }, [items]);

  const source = isTrash ? deleted : items;

  const list = useMemo(() => {
    let arr = [...source];

    switch (view) {
      case 'fav': arr = arr.filter((i) => i.isFavorite); break;
      case 'recent': arr = arr.filter((i) => i.updatedAt).slice(0, 8); break;
      case 'login': arr = arr.filter((i) => isLogin(i.type)); break;
      case 'passkey': arr = arr.filter((i) => i.type === 'passkey' || !!i.passkey); break;
      case 'note': arr = arr.filter((i) => i.type === 'secure_note'); break;
      case 'card': arr = arr.filter((i) => i.type === 'credit_card'); break;
      case 'health': arr = arr.filter((i) => isWeakPassword(i) || (hasLoginPassword(i) && (passwordUse.get(i.password || '') || 0) > 1)); break;
      default: break;
    }

    if (!isTrash) {
      if (chip === 'totp') arr = arr.filter((i) => !!i.totpSecret);
      if (chip === 'weak') arr = arr.filter(isWeakPassword);
      if (chip === 'passkey') arr = arr.filter((i) => !!i.passkey || i.type === 'passkey');
    }

    const q = query.trim().toLowerCase();
    if (q) {
      arr = arr.filter((i) =>
        (i.title || '').toLowerCase().includes(q) ||
        (i.username || '').toLowerCase().includes(q) ||
        (i.url || '').toLowerCase().includes(q) ||
        (i.tags || []).some((t) => t.toLowerCase().includes(q))
      );
    }

    arr.sort((a, b) => {
      if (isTrash) return (b.deletedAt || 0) - (a.deletedAt || 0);
      if (sort === 'name') return (a.title || '').localeCompare(b.title || '', 'zh-Hans-CN');
      return (b.updatedAt || b.createdAt || 0) - (a.updatedAt || a.createdAt || 0);
    });
    return arr;
  }, [source, view, chip, query, isTrash, sort, passwordUse]);

  /* 列表 key 必须唯一。
     历史数据里可能出现同 ID 的两条（v1 的 DeletedIDs 里重复过，迁移时又各造了一条占位记录），
     一旦 key 冲突，React 会丢掉对其中一行的追踪：切换栏目后这行不会被卸载，而是带着旧内容
     （标题 + 删除于）留在新列表里，看起来就是「回收站的数据跑到全部项目了」。刷新重建整棵树才恢复。
     这里按出现顺序补后缀，保证 key 唯一；数据层的去重只是兜底，渲染不能依赖它。 */
  const keyed = useMemo(() => {
    const seen = new Map<string, number>();
    return list.map((item) => {
      const n = (seen.get(item.id) || 0) + 1;
      seen.set(item.id, n);
      return { item, key: n === 1 ? item.id : `${item.id}#${n}` };
    });
  }, [list]);

  /* ------------------------------ 体检概览 ------------------------------ */

  const health = useMemo(() => {
    const logins = items.filter(hasLoginPassword);
    const weak = logins.filter(isWeakPassword).length;
    const reused = logins.filter((i) => (passwordUse.get(i.password || '') || 0) > 1).length;
    const no2fa = logins.filter((i) => !i.totpSecret && !i.passkey && i.type !== 'passkey').length;
    const risky = new Set(logins.filter((i) => isWeakPassword(i) || (passwordUse.get(i.password || '') || 0) > 1).map((i) => i.id));
    const score = logins.length === 0 ? 100 : Math.round(((logins.length - risky.size) / logins.length) * 100);
    return { total: logins.length, weak, reused, no2fa, score };
  }, [items, passwordUse]);

  /* ------------------------------ 选中项 ------------------------------ */

  useEffect(() => {
    if (list.length === 0) { setSelectedId(null); return; }
    if (!selectedId || !list.some((i) => i.id === selectedId)) {
      setSelectedId(list[0].id);
    }
  }, [list, selectedId]);

  const selected = list.find((i) => i.id === selectedId) || null;

  /* 同一站点下的其它条目（仅在详情栏展示，最多 5 条） */
  const related = useMemo(() => {
    if (!selected || isTrash) return [];
    if ((selected.type || 'password') === 'credit_card') return [];
    const h = hostOf(selected.url);
    if (!h) return [];
    return items.filter((i) => i.id !== selected.id && hostOf(i.url) === h).slice(0, 5);
  }, [items, selected, isTrash]);

  const reuseCount = selected?.password ? (passwordUse.get(selected.password) || 0) : 0;

  useEffect(() => {
    setSelectedId(null);
    setQuery('');
    setChip('all');
  }, [view]);

  /* ------------------------------ 键盘 ------------------------------ */

  useEffect(() => {
    const onFocusSearch = () => {
      searchRef.current?.focus();
      searchRef.current?.select();
    };
    window.addEventListener('lp:focus-search', onFocusSearch);
    return () => window.removeEventListener('lp:focus-search', onFocusSearch);
  }, []);

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      const meta = e.metaKey || e.ctrlKey;
      const typing = ['INPUT', 'TEXTAREA'].includes((document.activeElement as HTMLElement)?.tagName);
      if (meta && e.key.toLowerCase() === 'n') {
        e.preventDefault();
        if (!isTrash) openCreate();
        return;
      }
      if (!typing && (e.key === 'ArrowDown' || e.key === 'ArrowUp')) {
        if (!list.length) return;
        e.preventDefault();
        const idx = list.findIndex((i) => i.id === selectedId);
        const next = e.key === 'ArrowDown'
          ? Math.min(list.length - 1, idx + 1)
          : Math.max(0, idx - 1);
        setSelectedId(list[next].id);
        const row = listRef.current?.querySelector<HTMLElement>(`[data-row="${list[next].id}"]`);
        row?.scrollIntoView({ block: 'nearest' });
      }
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, [list, selectedId, isTrash]);

  /* ------------------------------ 动作 ------------------------------ */

  const copy = async (text: string, label: string) => {
    if (!text) return;
    try {
      await navigator.clipboard.writeText(text);
      toast(tr('已复制{v} · 60 秒后自动清除剪贴板', { v: label }), 'success');
      if (clipboardTimer.current) clearTimeout(clipboardTimer.current);
      clipboardTimer.current = window.setTimeout(() => { ClearClipboard(); }, 60000);
    } catch {
      toast(tr("复制失败，请检查剪贴板权限"), 'error');
    }
  };

  const openCreate = () => {
    setEditing(null);
    setDrawerMode('create');
    setDrawerOpen(true);
  };

  const openEdit = (item: core.PasswordItem) => {
    setEditing(item);
    setDrawerMode('edit');
    setDrawerOpen(true);
  };

  const toggleFavorite = async (item: core.PasswordItem) => {
    try {
      await UpdatePassword(new core.PasswordItem({ ...item, isFavorite: !item.isFavorite }));
      await load();
    } catch (err) {
      toast(tr("操作失败：") + String(err), 'error');
    }
  };

  const confirmDelete = async () => {
    if (!deleteTarget) return;
    setBusy(true);
    try {
      await DeletePassword(deleteTarget.id);
      setDeleteTarget(null);
      toast(tr("已移到回收站，可随时恢复"), 'success');
      await load();
    } catch (err) {
      toast(tr("删除失败：") + String(err), 'error');
    } finally {
      setBusy(false);
    }
  };

  const confirmPurge = async () => {
    if (!purgeTarget) return;
    setBusy(true);
    try {
      await HardDeletePassword(purgeTarget.id);
      setPurgeTarget(null);
      toast(tr("已彻底删除，无法恢复"), 'success');
      await load();
    } catch (err) {
      toast(tr("删除失败：") + String(err), 'error');
    } finally {
      setBusy(false);
    }
  };

  /* 一次性清掉 v1 迁移留下的占位墓碑（没有内容、也恢复不了）。 */
  const confirmPurgePhantoms = async () => {
    setBusy(true);
    try {
      const n = await PurgeLegacyPhantoms();
      setPurgePhantomsOpen(false);
      toast(n > 0 ? tr('已清理 {n} 条旧版本占位记录', { n }) : tr("没有可清理的占位记录"), 'success');
      await load();
    } catch (err) {
      toast(tr("清理失败：") + String(err), 'error');
    } finally {
      setBusy(false);
    }
  };

  const restore = async (item: core.PasswordItem) => {
    try {
      await RestoreDeleted(item.id);
      toast(tr("已恢复到「全部项目」"), 'success');
      await load();
    } catch (err) {
      toast(tr("恢复失败：") + String(err), 'error');
    }
  };

  const confirmRestoreVersion = async () => {
    if (!selected || restoreVer === null) return;
    setBusy(true);
    try {
      const ver = restoreVer;
      await RestoreVersion(selected.id, ver);
      setRestoreVer(null);
      toast(tr('已恢复到 v{v}，并生成一个新版本', { v: ver }), 'success');
      await load();
    } catch (err) {
      toast(tr("恢复失败：") + String(err), 'error');
    } finally {
      setBusy(false);
    }
  };

  /* ------------------------------ 渲染 ------------------------------ */

  const title = TITLES[view] || tr("全部项目");
  const weakIds = new Set(items.filter(isWeakPassword).map((i) => i.id));

  return (
    <>
      <section className="list-pane">
        <header className="list-head">
          <div className="list-title-row">
            <h1>{title}</h1>
            <span className="count-pill">{list.length}</span>
            <div className="spacer" />
            <button
              className={`icon-btn ${detailOpen ? 'active' : ''}`}
              title={detailOpen ? tr("收起详情栏 (⌘I)") : tr("展开详情栏 (⌘I)")}
              aria-label={detailOpen ? tr("收起详情栏") : tr("展开详情栏")}
              aria-pressed={detailOpen}
              onClick={() => onDetailOpen(!detailOpen)}
            >
              <Icon name={detailOpen ? 'panelRightClose' : 'panelRight'} size={16} />
            </button>
            <button
              className={`icon-btn ${sort === 'name' ? 'active' : ''}`}
              title={sort === 'updated' ? tr("当前：最近修改 · 点击按名称排序") : tr("当前：名称 A→Z · 点击按最近修改排序")}
              aria-label={sort === 'updated' ? tr("按名称排序") : tr("按最近修改排序")}
              onClick={() => {
                const next = sort === 'updated' ? 'name' : 'updated';
                setSort(next);
                toast(next === 'name' ? tr("已按名称排序") : tr("已按最近修改排序"));
              }}
            >
              <Icon name="sort" size={15} />
            </button>
            {isTrash && phantomIds.length > 0 && (
              <button
                className="btn btn-secondary btn-sm"
                onClick={() => setPurgePhantomsOpen(true)}
                title={tr("v1 迁移只记了被删条目的 ID，没有内容可恢复，可一次性清掉")}
              >
                <Icon name="trash" size={13} />{tr("清理占位记录")} {phantomIds.length}
              </button>
            )}
            {!isTrash && (
              <button className="btn btn-primary btn-sm" onClick={openCreate}>
                <Icon name="plus" size={13} />{tr("新建")}
              </button>
            )}
          </div>

          <div className="search-field">
            <Icon name="search" size={15} />
            <input
              ref={searchRef}
              type="text"
              placeholder={isTrash ? tr("搜索已删除的项目") : tr("搜索标题、账号、网址或标签")}
              value={query}
              onChange={(e) => setQuery(e.target.value)}
              spellCheck={false}
              autoComplete="off"
            />
            <span className="kbd">⌘K</span>
          </div>

          {!isTrash && view !== 'health' && list.length > 0 && (
            <div className="chips">
              {CHIPS.map((c) => (
                <button
                  key={c.id}
                  className={`chip ${chip === c.id ? 'active' : ''}`}
                  onClick={() => setChip(c.id)}
                >
                  {c.label}
                </button>
              ))}
            </div>
          )}
        </header>

        {view === 'health' && (
          <div className="health-sum">
            <div className="hs-top">
              <span className="hs-num">{health.score}</span>
              <span className="hs-max">/100</span>
              <span className={`hs-grade ${health.score >= 85 ? 'ok' : health.score >= 60 ? 'warn' : 'err'}`}>
                {health.score >= 85 ? tr("状况良好") : health.score >= 60 ? tr("有待改善") : tr("风险较高")}
              </span>
            </div>
            <div className={`hs-bar ${health.score >= 85 ? 'ok' : health.score >= 60 ? 'warn' : 'err'}`}>
              <i style={{ width: `${health.score}%` }} />
            </div>
            <div className="hs-stats">
              <div><b>{health.weak}</b><span>{tr("弱密码")}</span></div>
              <div><b>{health.reused}</b><span>{tr("重复使用")}</span></div>
              <div><b>{health.no2fa}</b><span>{tr("未开 2FA")}</span></div>
            </div>
            <p className="hs-note">{tr("共")} {health.total} {tr("个登录密码参与体检")}</p>
          </div>
        )}

        <div className="rows" ref={listRef}>
          {loading ? (
            <div className="list-empty">{tr("正在解锁密码库…")}</div>
          ) : list.length === 0 ? (
            <div className="list-empty">
              <Icon name={isTrash ? 'trash' : query ? 'search' : 'shieldCheck'} size={26} />
              <div>{query ? tr("没有匹配的项目") : isTrash ? tr("回收站是空的") : view === 'health' ? tr("没有发现风险项") : tr("这里还没有项目")}</div>
              <div style={{ marginTop: 4, fontSize: 12 }}>
                {query ? tr("换个关键词，或清除筛选条件") : isTrash ? tr("删除的项目会出现在这里，可随时恢复") : view === 'health' ? tr("弱密码与重复使用的密码会出现在这里") : tr("点击右上角「新建」添加第一条记录")}
              </div>
            </div>
          ) : (
            keyed.map(({ item, key }) => {
              const sub = isTrash
                ? tr('删除于 {v}', { v: fmtDateShort(item.deletedAt) })
                : item.type === 'secure_note'
                  ? tr("安全笔记")
                  : item.username || hostOf(item.url) || typeLabel(item.type);
              return (
                <button
                  key={key}
                  data-row={item.id}
                  className={`row ${item.id === selectedId ? 'active' : ''}`}
                  onClick={() => {
                    setSelectedId(item.id);
                    /* 点选条目通常意味着「我要看它」，收起状态下自动展开详情 */
                    if (!detailOpen) onDetailOpen(true);
                  }}
                >
                  <Favicon item={item} />
                  <span className="row-main">
                    <span className="row-title">{item.title || tr("(无标题)")}</span>
                    <span className="row-sub">{sub}</span>
                  </span>
                  <span className="row-meta">
                    {item.totpSecret && <Icon name="clock" size={13} />}
                    {(item.passkey || item.type === 'passkey') && <Icon name="fingerprint" size={13} />}
                    {!isTrash && weakIds.has(item.id) && (
                      <Icon name="alert" size={13} className="warn" />
                    )}
                  </span>
                </button>
              );
            })
          )}
        </div>

        <PaneResizer width={listWidth} onCommit={onListWidth} />
      </section>

      {detailOpen && (
        <section className="detail">
          {selected ? (
            <ItemDetail
              item={selected}
              deleted={isTrash}
              hasTwin={isTrash && twinIds.includes(selected.id)}
              weak={!isTrash && weakIds.has(selected.id)}
              reused={!!selected.password && reuseCount > 1}
              reuseCount={reuseCount}
              related={related}
              onEdit={() => openEdit(selected)}
              onFavorite={() => toggleFavorite(selected)}
              onDelete={() => setDeleteTarget(selected)}
              onRestore={() => restore(selected)}
              onPurge={() => setPurgeTarget(selected)}
              onCopy={copy}
              onOpenItem={setSelectedId}
              onCloseDetail={() => onDetailOpen(false)}
              onRestoreVersion={setRestoreVer}
            />
          ) : (
            <EmptyState
              icon="shieldCheck"
              title={isTrash ? tr("回收站为空") : tr("选择一个项目")}
              desc={isTrash ? tr("删除的项目会保留在这里，恢复后回到全部项目。") : tr("从左侧列表选择条目查看详情，或按 ⌘N 新建一条记录。")}
              action={!isTrash ? (
                <button className="btn btn-primary" onClick={openCreate}>
                  <Icon name="plus" size={14} />{tr("新建项目")}
                </button>
              ) : undefined}
            />
          )}
        </section>
      )}

      <ItemDrawer
        open={drawerOpen}
        mode={drawerMode}
        item={editing}
        onClose={() => setDrawerOpen(false)}
        onSaved={load}
      />

      <Dialog
        open={!!deleteTarget}
        title={tr("删除这个项目？")}
        description={tr('「{t}」将被移到回收站，完整历史一并保留，可随时恢复。', { t: deleteTarget?.title || '' })}
        confirmText={tr("移到回收站")}
        danger
        busy={busy}
        onCancel={() => setDeleteTarget(null)}
        onConfirm={confirmDelete}
      />

      <Dialog
        open={!!purgeTarget}
        title={tr("彻底删除？")}
        description={tr('「{t}」及其全部历史版本将被永久擦除，无法找回。', { t: purgeTarget?.title || '' })}
        confirmText={tr("彻底删除")}
        danger
        busy={busy}
        onCancel={() => setPurgeTarget(null)}
        onConfirm={confirmPurge}
      />

      <Dialog
        open={purgePhantomsOpen}
        title={tr("清理旧版本占位记录？")}
        description={tr('回收站里有 {n} 条 v1 迁移留下的占位记录——旧格式只保存了被删条目的 ID，没有内容，恢复不了。清理会把这些记录永久擦除，其它条目不受影响。', { n: phantomIds.length })}
        confirmText={tr('清理 {n} 条', { n: phantomIds.length })}
        danger
        busy={busy}
        onCancel={() => setPurgePhantomsOpen(false)}
        onConfirm={confirmPurgePhantoms}
      />

      <Dialog
        open={restoreVer !== null}
        title={tr('恢复到 v{v}？', { v: restoreVer ?? '' })}
        description={tr("当前内容会被该版本覆盖。恢复会生成一个新版本，已有历史不会被改写。")}
        confirmText={tr("恢复到此版本")}
        busy={busy}
        onCancel={() => setRestoreVer(null)}
        onConfirm={confirmRestoreVersion}
      />
    </>
  );
}
