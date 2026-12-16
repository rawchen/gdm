// 主题切换：暗黑（默认）与白天两套配色。
//
// 配色本身定义在 style.css 的 :root / html.light 变量块中，
// 这里只负责在 <html> 上挂载 light 类，并记录当前主题。

export const THEME_DARK = "dark";
export const THEME_LIGHT = "light";

// 与 index.html 首屏内联脚本共用同一个 key，
// 让页面在样式加载前就能先套用上次的主题，避免启动瞬间闪烁。
const STORAGE_KEY = "gdm.theme";

// normalizeTheme 归一化主题名称，非法值一律回退到暗黑主题
export function normalizeTheme(theme) {
    return theme === THEME_LIGHT ? THEME_LIGHT : THEME_DARK;
}

// applyTheme 应用主题并广播 theme:changed 事件
export function applyTheme(theme) {
    const t = normalizeTheme(theme);
    document.documentElement.classList.toggle("light", t === THEME_LIGHT);
    document.documentElement.setAttribute("data-theme", t);
    try {
        localStorage.setItem(STORAGE_KEY, t);
    } catch (e) {
        // 某些环境下 localStorage 不可用，忽略即可
    }
    document.dispatchEvent(new CustomEvent("theme:changed", { detail: t }));
    return t;
}
