import { useCallback, useEffect, useRef, useState } from 'react';
import { t as tr } from '../i18n';

export const LIST_MIN = 268;
export const LIST_MAX = 620;
export const LIST_DEFAULT = 348;

/** 详情栏至少要留出的宽度，避免拖宽列表把详情挤死 */
const DETAIL_MIN = 320;

/** 结合当前视口与侧栏实际宽度算出上限 */
export function clampListWidth(w: number): number {
  const side = (document.querySelector('.sidebar') as HTMLElement | null)?.offsetWidth ?? 238;
  const viewportMax = window.innerWidth - side - DETAIL_MIN;
  const max = Math.max(LIST_MIN + 24, Math.min(LIST_MAX, viewportMax));
  return Math.round(Math.min(max, Math.max(LIST_MIN, w)));
}

export function listWidthMax(): number {
  return clampListWidth(Number.MAX_SAFE_INTEGER);
}

/**
 * 列表栏与详情栏之间的拖拽分隔条。
 * 拖动时直接写 CSS 变量（避免每次 pointermove 触发 React 重渲染），松手才提交状态。
 */
export default function PaneResizer({
  width,
  onCommit,
}: {
  width: number;
  onCommit: (w: number) => void;
}) {
  const [dragging, setDragging] = useState(false);
  const [live, setLive] = useState(width);
  const dragRef = useRef<{ x: number; startW: number } | null>(null);
  const lastRef = useRef(width);

  useEffect(() => {
    if (!dragRef.current) setLive(width);
  }, [width]);

  const apply = useCallback((w: number) => {
    lastRef.current = w;
    const app = document.querySelector('.app') as HTMLElement | null;
    app?.style.setProperty('--list-w', `${w}px`);
    setLive(w);
  }, []);

  const stopDrag = useCallback(() => {
    if (!dragRef.current) return;
    dragRef.current = null;
    setDragging(false);
    document.body.classList.remove('resizing');
    onCommit(lastRef.current);
  }, [onCommit]);

  useEffect(() => () => document.body.classList.remove('resizing'), []);

  const onPointerDown = (e: React.PointerEvent<HTMLDivElement>) => {
    if (e.button !== 0) return;
    e.preventDefault();
    /* 捕获指针，鼠标移出把手也能继续拖；不支持或合成事件时降级 */
    try { e.currentTarget.setPointerCapture(e.pointerId); } catch { /* 忽略 */ }
    dragRef.current = { x: e.clientX, startW: width };
    lastRef.current = width;
    setDragging(true);
    document.body.classList.add('resizing');
  };

  const onPointerMove = (e: React.PointerEvent<HTMLDivElement>) => {
    const d = dragRef.current;
    if (!d) return;
    apply(clampListWidth(d.startW + (e.clientX - d.x)));
  };

  const onPointerUp = (e: React.PointerEvent<HTMLDivElement>) => {
    if (e.currentTarget.hasPointerCapture(e.pointerId)) {
      e.currentTarget.releasePointerCapture(e.pointerId);
    }
    stopDrag();
  };

  const onKeyDown = (e: React.KeyboardEvent<HTMLDivElement>) => {
    const step = e.shiftKey ? 48 : 8;
    let next: number | null = null;
    if (e.key === 'ArrowLeft') next = width - step;
    else if (e.key === 'ArrowRight') next = width + step;
    else if (e.key === 'Home') next = LIST_MIN;
    else if (e.key === 'End') next = listWidthMax();
    else if (e.key === 'Enter' || e.key === ' ') next = LIST_DEFAULT;
    if (next === null) return;
    e.preventDefault();
    const v = clampListWidth(next);
    apply(v);
    onCommit(v);
  };

  const reset = () => {
    const v = clampListWidth(LIST_DEFAULT);
    apply(v);
    onCommit(v);
  };

  return (
    <div
      className={`pane-resizer${dragging ? ' dragging' : ''}`}
      role="separator"
      aria-orientation="vertical"
      aria-label={tr("调整列表栏宽度")}
      aria-valuemin={LIST_MIN}
      aria-valuemax={listWidthMax()}
      aria-valuenow={live}
      aria-valuetext={tr('{n} 像素', { n: live })}
      tabIndex={0}
      title={tr("拖动调整列表栏宽度 · 双击复位")}
      onPointerDown={onPointerDown}
      onPointerMove={onPointerMove}
      onPointerUp={onPointerUp}
      onPointerCancel={stopDrag}
      onDoubleClick={reset}
      onKeyDown={onKeyDown}
    >
      <span className="pane-resizer-grip" aria-hidden="true" />
      {dragging && <span className="pane-resizer-badge">{live} px</span>}
    </div>
  );
}
