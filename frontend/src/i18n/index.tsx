// 轻量 i18n：没有引入 i18next —— 需求只有「中 / 英两种、由用户切换」，
// 一个词表加一个 context 就够了，少一层依赖也少一层构建风险。
//
// 语言来源优先级：本地记录 → 系统语言（zh* 用中文，其余用英文）→ 中文。
// 切换后写入 localStorage，并同步 <html lang>，让浏览器与读屏器拿到正确语言。
import {
  createContext,
  useCallback,
  useContext,
  useEffect,
  useMemo,
  useState,
  type ReactNode,
} from 'react';
import en from './en';

export type Lang = 'zh-CN' | 'en';

const STORAGE_KEY = 'lp-lang';

/** 当前语言。模块级变量，供非组件代码（格式化函数）直接读取。 */
let currentLang: Lang = 'zh-CN';

/** 系统语言是中文就用中文，否则英文。 */
function detectLang(): Lang {
  try {
    const saved = localStorage.getItem(STORAGE_KEY);
    if (saved === 'zh-CN' || saved === 'en') return saved;
  } catch { /* 隐私模式等场景忽略 */ }
  try {
    const nav = (navigator.language || '').toLowerCase();
    return nav.startsWith('zh') ? 'zh-CN' : 'en';
  } catch { /* 忽略 */ }
  return 'zh-CN';
}

currentLang = detectLang();

/**
 * 翻译。首个参数是中文原文，也是词表 key；变量用 `{name}` 占位。
 *
 * 组件内请用 useT()：它在语言变化时返回新的函数，组件会跟着重渲染。
 * 这个模块级版本给非组件代码（如 relativeTime）用，效果相同。
 */
export function t(zh: string, vars?: Record<string, string | number>): string {
  let out = currentLang === 'en' ? (en[zh] ?? zh) : zh;
  if (vars) {
    for (const k of Object.keys(vars)) {
      out = out.split(`{${k}}`).join(String(vars[k]));
    }
  }
  return out;
}

/** 当前语言（仅供非 hook 场景读取）。 */
export function getLang(): Lang {
  return currentLang;
}

interface I18nValue {
  lang: Lang;
  setLang: (l: Lang) => void;
}

const I18nCtx = createContext<I18nValue>({ lang: 'zh-CN', setLang: () => {} });

export function I18nProvider({ children }: { children: ReactNode }) {
  const [lang, setLangState] = useState<Lang>(() => detectLang());

  useEffect(() => {
    currentLang = lang;
    document.documentElement.lang = lang;
    try { localStorage.setItem(STORAGE_KEY, lang); } catch { /* 忽略 */ }
  }, [lang]);

  // 切换语言后重载一次界面。
  //
  // 部分文案在模块级常量里只计算一次（侧边栏导航、类型标签），靠 context
  // 重渲染覆盖不到；重载是最省事、也不会留下「半截旧语言」的做法。
  // 影响仅限设置页与解锁页，这两处都没有未保存的表单。
  const setLang = useCallback((l: Lang) => {
    setLangState(l);
    currentLang = l;
    try { localStorage.setItem(STORAGE_KEY, l); } catch { /* 忽略 */ }
    window.setTimeout(() => window.location.reload(), 30);
  }, []);
  const value = useMemo(() => ({ lang, setLang }), [lang, setLang]);

  return <I18nCtx.Provider value={value}>{children}</I18nCtx.Provider>;
}

export function useI18n(): I18nValue {
  return useContext(I18nCtx);
}

/** 组件内取翻译函数：语言一变就换一个新函数，订阅它的组件随之重渲染。 */
export function useT(): (zh: string, vars?: Record<string, string | number>) => string {
  const { lang } = useI18n();
  return useCallback((zh: string, vars?: Record<string, string | number>) => {
    let out = lang === 'en' ? (en[zh] ?? zh) : zh;
    if (vars) {
      for (const k of Object.keys(vars)) {
        out = out.split(`{${k}}`).join(String(vars[k]));
      }
    }
    return out;
  }, [lang]);
}

/**
 * 语言切换控件。
 *
 * 放在解锁页和设置页：非中文用户第一次打开看到的就是解锁页，
 * 如果切换入口只在设置里，他得先读懂中文界面才能进去改语言。
 */
export function LangToggle({ compact = false }: { compact?: boolean }) {
  const { lang, setLang } = useI18n();
  const btn = (id: Lang, text: string) => (
    <button
      type="button"
      onClick={() => setLang(id)}
      aria-pressed={lang === id}
      title={id === 'zh-CN' ? '简体中文' : 'English'}
      style={{
        padding: compact ? '3px 8px' : '5px 12px',
        fontSize: compact ? 11 : 12,
        borderRadius: 999,
        border: '1px solid var(--border)',
        background: lang === id ? 'var(--surface-3)' : 'transparent',
        color: lang === id ? 'var(--text)' : 'var(--muted)',
        cursor: 'pointer',
        fontWeight: lang === id ? 600 : 400,
        lineHeight: 1.6,
      }}
    >
      {text}
    </button>
  );

  return (
    <span style={{ display: 'inline-flex', gap: 6, alignItems: 'center' }}>
      {btn('zh-CN', '中文')}
      {btn('en', 'English')}
    </span>
  );
}
