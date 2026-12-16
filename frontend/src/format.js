const UNITS = ["B", "KB", "MB", "GB", "TB", "PB"];

export function formatSize(bytes) {
    if (bytes === null || bytes === undefined || bytes < 0) return "--";
    if (bytes === 0) return "0 B";
    let n = bytes;
    let i = 0;
    while (n >= 1024 && i < UNITS.length - 1) {
        n /= 1024;
        i++;
    }
    return `${n.toFixed(i === 0 ? 0 : 1)} ${UNITS[i]}`;
}

export function formatSpeed(bytes) {
    if (!bytes || bytes <= 0) return "0 B/s";
    return formatSize(bytes) + "/s";
}

export function formatDuration(seconds) {
    if (seconds === null || seconds === undefined || seconds < 0) return "--";
    const s = Math.floor(seconds);
    if (s === 0) return "0 秒";
    const d = Math.floor(s / 86400);
    const h = Math.floor((s % 86400) / 3600);
    const m = Math.floor((s % 3600) / 60);
    const sec = s % 60;
    let out = "";
    if (d > 0) out += `${d} 天 `;
    if (h > 0) out += `${h} 小时 `;
    if (m > 0) out += `${m} 分 `;
    out += `${sec} 秒`;
    return out;
}

export function formatTime(value) {
    if (!value) return "--";
    const d = new Date(value);
    if (isNaN(d.getTime()) || d.getTime() <= 0) return "--";
    const p = (n) => String(n).padStart(2, "0");
    return `${d.getFullYear()}-${p(d.getMonth() + 1)}-${p(d.getDate())} ${p(d.getHours())}:${p(d.getMinutes())}:${p(d.getSeconds())}`;
}

export const STATUS_TEXT = {
    waiting: "等待",
    connecting: "连接中",
    running: "下载中",
    paused: "已暂停",
    done: "已完成",
    failed: "失败",
};

export function statusText(status) {
    return STATUS_TEXT[status] || status || "--";
}

export function isTaskActive(status) {
    return status === "running" || status === "connecting";
}

export function canStartTask(status) {
    return status !== "done" && !isTaskActive(status);
}

export function canPauseTask(status) {
    return isTaskActive(status);
}

export function startActionText(status) {
    return status === "paused" ? "继续" : "开始";
}

// runActionKind 返回当前状态下唯一可用的运行操作，界面只展示这一项，不做置灰。
export function runActionKind(status) {
    if (isTaskActive(status)) return "pause";
    if (status === "done") return "redownload";
    return "start";
}

export function toggleRunText(status) {
    switch (runActionKind(status)) {
        case "pause":
            return "暂停";
        case "redownload":
            return "重新下载";
        default:
            return startActionText(status);
    }
}

function fileSvg(glyph) {
    return `<svg xmlns="http://www.w3.org/2000/svg" width="24" height="24" viewBox="0 0 24 24" aria-hidden="true" focusable="false"><g transform="translate(12 12) scale(2) translate(-12 -14.5)">${glyph}</g></svg>`;
}

// 苹果标志路径（384x512），配合 appleLogo 平移缩放复用。
const APPLE_PATH = "M318.7 268.7c-.2-36.7 16.4-64.4 50-84.8-18.8-26.9-47.2-41.7-84.7-44.6-35.5-2.8-74.3 20.7-88.5 20.7-15 0-49.4-19.7-76.4-19.7C63.3 141.2 4 184.8 4 273.5q0 39.3 14.4 81.2c12.8 36.7 59 126.7 107.2 125.2 25.2-.6 43-17.9 75.8-17.9 31.8 0 48.3 17.9 76.4 17.9 48.6-.7 90.4-82.5 102.6-119.3-65.2-30.7-61.7-90-61.7-91.9zm-56.6-164.2c27.3-32.4 24.8-61.9 24-72.5-24.1 1.4-52 16.4-67.9 34.9-17.5 19.8-27.8 44.3-25.6 71.9 26.1 2 49.9-11.4 69.5-34.3z";

// 浅色底衬 + 深色苹果标志，深色主题下依然清晰。
function appleLogo(tx, ty, scale) {
    return `<g transform="translate(${tx} ${ty}) scale(${scale})"><path d="${APPLE_PATH}" fill="#1F2937"/></g>`;
}

const FILE_SVG = {
    archive: fileSvg(`
        <rect x="7.4" y="11.1" width="9.2" height="6.8" rx="1.4" fill="#F3E8FF" stroke="#7C3AED" stroke-width="1.2"/>
        <path d="M10.8 11.1v6.8M13.2 11.1v6.8" stroke="#7C3AED" stroke-width="1.2"/>
    `),
    pdf: fileSvg(`
        <rect x="7.4" y="11" width="9.2" height="7" rx="1.4" fill="#FEE2E2" stroke="#DC2626" stroke-width="1.2"/>
        <path d="M9.3 13.2h5.4M9.3 15.2h5.4M9.3 17.2h3.4" stroke="#DC2626" stroke-width="1.2" stroke-linecap="round"/>
    `),
    doc: fileSvg(`
        <rect x="7.4" y="11" width="9.2" height="7" rx="1.4" fill="#DBEAFE" stroke="#2563EB" stroke-width="1.2"/>
        <path d="M9.3 13.2h5.4M9.3 15.2h5.4M9.3 17.2h3.4" stroke="#2563EB" stroke-width="1.2" stroke-linecap="round"/>
    `),
    sheet: fileSvg(`
        <rect x="7.4" y="11" width="9.2" height="7" rx="1.4" fill="#DCFCE7" stroke="#16A34A" stroke-width="1.2"/>
        <path d="M7.4 13.5h9.2M7.4 16h9.2M11 11v7" stroke="#16A34A" stroke-width="1.1"/>
    `),
    slide: fileSvg(`
        <rect x="7.4" y="11" width="9.2" height="7" rx="1.4" fill="#FFEDD5" stroke="#EA580C" stroke-width="1.2"/>
        <path d="M10.4 13.4h5.2v3.2h-5.2zM12.2 13.4v3.2" fill="#FFF7ED" stroke="#EA580C" stroke-width="1.1"/>
    `),
    text: fileSvg(`
        <rect x="7.4" y="11" width="9.2" height="7" rx="1.4" fill="#E2E8F0" stroke="#475569" stroke-width="1.2"/>
        <path d="M9.3 13.2h5.4M9.3 15.2h5.4M9.3 17.2h3.4" stroke="#475569" stroke-width="1.2" stroke-linecap="round"/>
    `),
    audio: fileSvg(`
        <path d="M10 16.5V12.2l5-1.3v4.3" fill="none" stroke="#DB2777" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round"/>
        <circle cx="9.8" cy="16.7" r="1.8" fill="#F472B6" stroke="#DB2777" stroke-width="1.1"/>
        <circle cx="14.8" cy="15.4" r="1.8" fill="#F472B6" stroke="#DB2777" stroke-width="1.1"/>
    `),
    video: fileSvg(`
        <rect x="7.5" y="11.2" width="9" height="6.6" rx="1.6" fill="#FFE4E6" stroke="#E11D48" stroke-width="1.2"/>
        <path d="m11 13 3.6 1.9L11 16.8V13Z" fill="#FB7185" stroke="#E11D48" stroke-width="1.1" stroke-linejoin="round"/>
    `),
    app: fileSvg(`
        <path d="M10.2 12.8 7.9 15l2.3 2.2M13.8 12.8 16.1 15l-2.3 2.2" fill="none" stroke="#059669" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round"/>
        <circle cx="12" cy="15" r="1" fill="#34D399" stroke="#059669" stroke-width="1"/>
    `),
    image: fileSvg(`
        <rect x="7.5" y="11.2" width="9" height="6.6" rx="1.4" fill="#CFFAFE" stroke="#0891B2" stroke-width="1.2"/>
        <circle cx="10" cy="13.2" r="1" fill="#FDE68A" stroke="#D97706" stroke-width=".8"/>
        <path d="m8.2 17 2.8-2.7 2 1.9 1.6-1.4 1.5 2.2" fill="none" stroke="#0891B2" stroke-width="1.2" stroke-linecap="round" stroke-linejoin="round"/>
    `),
    disc: fileSvg(`
        <circle cx="12" cy="14.5" r="3.8" fill="#FEF3C7" stroke="#D97706" stroke-width="1.2"/>
        <circle cx="12" cy="14.5" r="1.1" fill="#F59E0B"/>
        <path d="M12 10.7v1.1M12 17.2v1.1M8.2 14.5h1.1M14.7 14.5h1.1" stroke="#D97706" stroke-width="1"/>
    `),
    package: fileSvg(`
        <path d="M7.6 11.8 12 9.4l4.4 2.4v4.6L12 18.8l-4.4-2.4v-4.6Z" fill="#DBEAFE" stroke="#2563EB" stroke-width="1.2" stroke-linejoin="round"/>
        <path d="m7.6 11.8 4.4 2.4 4.4-2.4M12 14.2v4.6" fill="none" stroke="#2563EB" stroke-width="1.2" stroke-linejoin="round"/>
    `),
    code: fileSvg(`
        <rect x="7.4" y="11" width="9.2" height="7" rx="1.4" fill="#E0E7FF" stroke="#4F46E5" stroke-width="1.2"/>
        <path d="M10.5 13.3 9 14.5l1.5 1.2M13.5 13.3 15 14.5l-1.5 1.2M12.7 12.9l-1.4 3.2" fill="none" stroke="#4F46E5" stroke-width="1.1" stroke-linecap="round" stroke-linejoin="round"/>
    `),
    script: fileSvg(`
        <rect x="7.4" y="11" width="9.2" height="7" rx="1.4" fill="#CCFBF1" stroke="#0D9488" stroke-width="1.2"/>
        <path d="M9.4 13.4 11 14.8l-1.6 1.4M12.3 16.3h2.9" fill="none" stroke="#0D9488" stroke-width="1.1" stroke-linecap="round" stroke-linejoin="round"/>
    `),
    config: fileSvg(`
        <rect x="7.4" y="11" width="9.2" height="7" rx="1.4" fill="#F1F5F9" stroke="#64748B" stroke-width="1.2"/>
        <path d="M9.2 13.5h5.6M9.2 15.7h5.6" stroke="#64748B" stroke-width="1.1" stroke-linecap="round"/>
        <circle cx="11" cy="13.5" r="1.1" fill="#F1F5F9" stroke="#64748B" stroke-width="1"/>
        <circle cx="13.6" cy="15.7" r="1.1" fill="#F1F5F9" stroke="#64748B" stroke-width="1"/>
    `),
    font: fileSvg(`
        <rect x="7.4" y="11" width="9.2" height="7" rx="1.4" fill="#F3E8FF" stroke="#7C3AED" stroke-width="1.2"/>
        <path d="M10 16.6 12 12.7l2 3.9M10.6 15.3h2.8" fill="none" stroke="#7C3AED" stroke-width="1.2" stroke-linecap="round" stroke-linejoin="round"/>
    `),
    design: fileSvg(`
        <rect x="7.4" y="11" width="9.2" height="7" rx="1.4" fill="#FCE7F3" stroke="#DB2777" stroke-width="1.2"/>
        <path d="m9.3 16.6.6-2.1 3.1-3.1 1.5 1.5-3.1 3.1-2.1.6Z" fill="#FBCFE8" stroke="#DB2777" stroke-width="1" stroke-linejoin="round"/>
    `),
    exe: fileSvg(`
        <rect x="8.2" y="11.3" width="3.5" height="3.5" rx=".6" fill="#3B82F6" stroke="#1D4ED8" stroke-width=".8"/>
        <rect x="12.3" y="11.3" width="3.5" height="3.5" rx=".6" fill="#93C5FD" stroke="#1D4ED8" stroke-width=".8"/>
        <rect x="8.2" y="15.2" width="3.5" height="3.5" rx=".6" fill="#93C5FD" stroke="#1D4ED8" stroke-width=".8"/>
        <rect x="12.3" y="15.2" width="3.5" height="3.5" rx=".6" fill="#3B82F6" stroke="#1D4ED8" stroke-width=".8"/>
    `),
    apk: fileSvg(`
        <rect x="7.4" y="11" width="9.2" height="7" rx="1.4" fill="#F0FDF4" stroke="#16A34A" stroke-width="1.2"/>
        <path d="M9.6 16.2v-1.6a2.4 2.4 0 0 1 4.8 0v1.6" fill="#BBF7D0" stroke="#15803D" stroke-width="1.1" stroke-linejoin="round"/>
        <path d="M10.6 12.8 10 11.9M13.4 12.8 14 11.9" fill="none" stroke="#15803D" stroke-width="1" stroke-linecap="round"/>
        <circle cx="11" cy="13.9" r=".55" fill="#15803D"/>
        <circle cx="13" cy="13.9" r=".55" fill="#15803D"/>
        <path d="M11.4 15.4h1.2" stroke="#15803D" stroke-width=".9" stroke-linecap="round"/>
    `),
    dmg: fileSvg(`
        <rect x="7.4" y="11" width="9.2" height="7" rx="1.4" fill="#F2F2F7" stroke="#C7C7CC" stroke-width="1.2"/>
        ${appleLogo(9.73, 11.51, 0.0118)}
    `),
    ipa: fileSvg(`
        <rect x="9.3" y="9.5" width="5.4" height="9" rx="1.5" fill="#F2F2F7" stroke="#C7C7CC" stroke-width="1"/>
        <path d="M11.4 10.9h1.2" stroke="#C7C7CC" stroke-width=".8" stroke-linecap="round"/>
        ${appleLogo(9.98, 11.44, 0.0105)}
        <circle cx="12" cy="17.3" r=".55" fill="none" stroke="#C7C7CC" stroke-width=".7"/>
    `),
    pkg: fileSvg(`
        <rect x="8" y="9.8" width="8" height="8.4" rx="1.8" fill="#F2F2F7" stroke="#C7C7CC" stroke-width="1"/>
        ${appleLogo(9.5, 10.71, 0.013)}
    `),
};

// 复合扩展名（如 demo.tar.gz）需要整体匹配，否则只会识别到最后一段。
const COMPOUND_EXT = ["tar.gz", "tar.bz2", "tar.xz", "tar.zst", "tar.lzma", "tar.br"];

const FILE_ICON_KIND = {
    // 压缩包 / 归档
    zip: "archive", rar: "archive", "7z": "archive", tar: "archive", gz: "archive", bz2: "archive",
    xz: "archive", zst: "archive", lz: "archive", lzma: "archive", lz4: "archive", cab: "archive",
    arj: "archive", tgz: "archive", txz: "archive", z: "archive", br: "archive",
    "tar.gz": "archive", "tar.bz2": "archive", "tar.xz": "archive", "tar.zst": "archive",
    "tar.lzma": "archive", "tar.br": "archive",

    // 文档
    pdf: "pdf",
    doc: "doc", docx: "doc", docm: "doc", dot: "doc", dotx: "doc", rtf: "doc", odt: "doc", pages: "doc",
    xls: "sheet", xlsx: "sheet", xlsm: "sheet", xlsb: "sheet", csv: "sheet", ods: "sheet", numbers: "sheet",
    ppt: "slide", pptx: "slide", pptm: "slide", odp: "slide", key: "slide",
    txt: "text", md: "text", markdown: "text", log: "text", epub: "text", mobi: "text", azw3: "text",

    // 音频
    mp3: "audio", flac: "audio", wav: "audio", aac: "audio", ogg: "audio", oga: "audio", m4a: "audio",
    aiff: "audio", aif: "audio", wma: "audio", opus: "audio", amr: "audio", mid: "audio", midi: "audio",

    // 视频
    mp4: "video", mkv: "video", avi: "video", mov: "video", flv: "video", webm: "video", wmv: "video",
    mpeg: "video", mpg: "video", m4v: "video", m2ts: "video", ts: "video", m3u8: "video", vob: "video",
    rmvb: "video", asf: "video", "3gp": "video", f4v: "video",

    // 安装包 / 可执行程序
    exe: "exe", msi: "exe", apk: "apk", ipa: "ipa", dmg: "dmg", pkg: "pkg",
    deb: "app", rpm: "app",
    appimage: "app", snap: "app", flatpak: "app", jar: "app", war: "app", ear: "app", appx: "app",
    msix: "app", whl: "app", gem: "app", nupkg: "app", crx: "app", xpi: "app", app: "app",

    // 图片
    jpg: "image", jpeg: "image", jpe: "image", jfif: "image", png: "image", gif: "image", webp: "image",
    svg: "image", bmp: "image", ico: "image", cur: "image", tif: "image", tiff: "image", avif: "image",
    heic: "image", heif: "image", tga: "image", pcx: "image", raw: "image",

    // 设计稿
    psd: "design", ai: "design", sketch: "design", fig: "design", xd: "design", afdesign: "design",

    // 字体
    ttf: "font", otf: "font", woff: "font", woff2: "font", eot: "font", fon: "font",

    // 源代码
    c: "code", h: "code", cpp: "code", cc: "code", cxx: "code", hpp: "code", cs: "code", java: "code",
    kt: "code", kts: "code", go: "code", py: "code", rb: "code", php: "code", js: "code", mjs: "code",
    cjs: "code", jsx: "code", tsx: "code", rs: "code", swift: "code", lua: "code", r: "code",
    scala: "code", dart: "code", groovy: "code", vue: "code", svelte: "code", html: "code", htm: "code",
    xhtml: "code", css: "code", scss: "code", sass: "code", less: "code", xml: "config",

    // 配置
    json: "config", jsonc: "config", yaml: "config", yml: "config", toml: "config", ini: "config",
    cfg: "config", conf: "config", config: "config", env: "config", properties: "config",
    reg: "config", plist: "config", lock: "config",

    // 脚本
    sh: "script", bash: "script", zsh: "script", fish: "script", ksh: "script", bat: "script",
    cmd: "script", ps1: "script", psm1: "script", vbs: "script", awk: "script",

    // 磁盘 / 镜像
    iso: "disc", img: "disc", vhd: "disc", vhdx: "disc", qcow2: "disc", wim: "disc", toast: "disc",

    // 其它
    torrent: "package", wasm: "package", node: "package", db: "package", sqlite: "package", dat: "package",
    bin: "package", obj: "package", dll: "package", so: "package", dylib: "package", class: "package",
};

export function fileIcon(fileName) {
    if (!fileName) return FILE_SVG.package;
    const lower = fileName.toLowerCase();
    for (const key of COMPOUND_EXT) {
        if (lower.endsWith(`.${key}`)) return FILE_SVG[FILE_ICON_KIND[key] || "package"];
    }
    const ext = lower.split(".").pop();
    return FILE_SVG[FILE_ICON_KIND[ext] || "package"];
}

export function fileType(fileName) {
    if (!fileName) return "未知";
    const lower = fileName.toLowerCase();
    for (const key of COMPOUND_EXT) {
        if (lower.endsWith(`.${key}`)) return key.toUpperCase();
    }
    const idx = fileName.lastIndexOf(".");
    if (idx < 0) return "未知";
    return fileName.slice(idx + 1).toUpperCase();
}

export function percentOf(task) {
    if (!task) return 0;
    if (!task.totalSize || task.totalSize <= 0) return 0;
    return Math.min(100, (task.downloaded / task.totalSize) * 100);
}

// progressPercentText 列表「进度」列的文案：整数百分比（如 76%），
// 文件大小未知时无法计算进度，显示占位符；
// 向下取整，避免尚未完成就显示 100%
export function progressPercentText(task) {
    if (!task || !task.totalSize || task.totalSize <= 0) return "--";
    return `${Math.floor(percentOf(task))}%`;
}

export function remainingSeconds(task) {
    if (!task) return -1;
    if (task.status === "done") return 0;
    if (!task.totalSize || task.totalSize <= 0 || !task.speed || task.speed <= 0) return -1;
    const left = task.totalSize - task.downloaded;
    if (left <= 0) return 0;
    return Math.floor(left / task.speed);
}

// 剩余时间是估算值，单独按 1 秒节流展示；
// 已下载大小 / 传输速度仍随 task:update 以每秒 5 次的频率刷新。
const REMAIN_DISPLAY_INTERVAL = 1000;
const remainCache = new Map();

function cachedRemainText(key, compute) {
    const now = Date.now();
    const hit = remainCache.get(key);
    if (hit && now - hit.at < REMAIN_DISPLAY_INTERVAL) {
        return hit.text;
    }
    const text = compute();
    remainCache.set(key, { text, at: now });
    return text;
}

export function remainingText(task) {
    if (!task) return "--";
    if (task.status === "done") {
        remainCache.delete(`task:${task.id}`);
        return "--";
    }
    return cachedRemainText(`task:${task.id}`, () => formatDuration(remainingSeconds(task)));
}

export function remainingStatsText(runningTasks) {
    const running = (runningTasks || []).filter((t) => t.status === "running");
    if (!running.length) {
        remainCache.delete("__stats__");
        return "--";
    }
    return cachedRemainText("__stats__", () => {
        const remain = Math.max(...running.map((t) => remainingSeconds(t)));
        return remain >= 0 ? formatDuration(remain) : "--";
    });
}
