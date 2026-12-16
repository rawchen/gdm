import { state, emit } from "./store.js";
import { api } from "./api.js";
import { fileIcon, fileType, formatSize } from "./format.js";
import { applyTheme, normalizeTheme, THEME_DARK, THEME_LIGHT } from "./theme.js";

const $ = (id) => document.getElementById(id);

function splitPath(filePath) {
    const trimmed = (filePath || "").replace(/[\\/]+$/, "");
    const idx = Math.max(trimmed.lastIndexOf("\\"), trimmed.lastIndexOf("/"));
    return {
        dir: idx >= 0 ? trimmed.slice(0, idx) : "",
        name: trimmed.slice(idx + 1),
    };
}

function joinPath(dir, name) {
    if (!dir) return name || "";
    if (!name) return dir;
    const sep = dir.includes("\\") ? "\\" : "/";
    return dir.replace(/[\\/]+$/, "") + sep + name;
}

export function openModal(id) {
    $(id).classList.add("open");
}

export function closeModal(id) {
    $(id).classList.remove("open");
}

let toastTimer = null;

export function toast(message, isError = false) {
    const el = $("toast");
    el.textContent = message;
    el.classList.toggle("err", !!isError);
    el.classList.add("show");
    if (toastTimer) clearTimeout(toastTimer);
    toastTimer = setTimeout(() => el.classList.remove("show"), 3200);
}

export function confirmDialog(title, text, yesLabel = "确定", showFileOption = false) {
    return new Promise((resolve) => {
        $("confirm-title").textContent = title;
        $("confirm-text").textContent = text;
        $("confirm-yes").textContent = yesLabel;
        $("confirm-file-wrap").classList.toggle("hidden", !showFileOption);
        $("confirm-delete-file").checked = false;
        const yes = $("confirm-yes");
        const no = $("confirm-no");
        const cleanup = (result) => {
            yes.removeEventListener("click", onYes);
            no.removeEventListener("click", onNo);
            closeModal("modal-confirm");
            resolve(result);
        };
        const onYes = () => cleanup(true);
        const onNo = () => cleanup(false);
        yes.addEventListener("click", onYes);
        no.addEventListener("click", onNo);
        openModal("modal-confirm");
    });
}

export function initDialogs() {
    document.querySelectorAll("[data-close]").forEach((btn) => {
        btn.addEventListener("click", () => {
            if (btn.dataset.close === "modal-options") revertThemePreview();
            closeModal(btn.dataset.close);
        });
    });

    const noBackdropClose = new Set(["modal-confirm", "modal-new-task", "modal-file-info"]);
    document.querySelectorAll(".modal").forEach((modal) => {
        modal.addEventListener("mousedown", (e) => {
            if (e.target === modal && !noBackdropClose.has(modal.id)) {
                if (modal.id === "modal-options") revertThemePreview();
                closeModal(modal.id);
            }
        });
    });

    // ---- 新建任务 ----
    $("nt-ok").addEventListener("click", onNewTaskConfirm);
    $("nt-url").addEventListener("keydown", (e) => {
        if (e.key === "Enter") onNewTaskConfirm();
    });

    // ---- 文件信息 ----
    $("fi-browse").addEventListener("click", async () => {
        const current = splitPath($("fi-path").value);
        const name = $("fi-filename").value.trim() || current.name;
        const path = await api.saveFileDialog("另存为", current.dir, name);
        if (path) {
            const picked = splitPath(path);
            $("fi-path").value = path;
            $("fi-filename").value = picked.name;
            refreshFileType();
        }
    });
    $("fi-filename").addEventListener("input", () => {
        const name = $("fi-filename").value.trim();
        if (name) {
            $("fi-path").value = joinPath(splitPath($("fi-path").value).dir, name);
        }
        refreshFileType();
    });
    $("fi-path").addEventListener("input", () => {
        const name = splitPath($("fi-path").value).name;
        if (name) {
            $("fi-filename").value = name;
            refreshFileType();
        }
    });
    $("fi-later").addEventListener("click", () => submitFileInfo(false));
    $("fi-start").addEventListener("click", () => submitFileInfo(true));
    refreshFileType();

    // ---- 设置 ----
    $("opt-ok").addEventListener("click", saveOptions);
    $("opt-light-theme").addEventListener("change", (e) => {
        // 实时预览主题，未保存就关闭弹窗时会回滚到上次保存的状态
        applyTheme(e.target.checked ? THEME_LIGHT : THEME_DARK);
    });
    // 主题被其他途径改动时，同步设置里的开关状态
    document.addEventListener("theme:changed", (e) => {
        $("opt-light-theme").checked = e.detail === THEME_LIGHT;
    });
    $("opt-proxy-type").addEventListener("change", toggleProxyManual);
    $("opt-save-browse").addEventListener("click", async () => {
        const dir = await api.selectDirectory($("opt-save-path").value);
        if (dir) $("opt-save-path").value = dir;
    });
    document.querySelectorAll("#opt-tabs .tab").forEach((tab) => {
        tab.addEventListener("click", () => {
            document.querySelectorAll("#opt-tabs .tab").forEach((t) => t.classList.remove("active"));
            tab.classList.add("active");
            document.querySelectorAll(".opt-page").forEach((p) => p.classList.remove("active"));
            const page = document.querySelector(`.opt-page[data-opage="${tab.dataset.otab}"]`);
            if (page) page.classList.add("active");
        });
    });
}

export function openNewTask() {
    $("nt-url").value = "";
    $("nt-user").value = "";
    $("nt-pass").value = "";
    $("nt-cookie").value = "";
    $("nt-referer").value = "";
    $("nt-error").textContent = "";
    $("nt-auth").open = false;
    openModal("modal-new-task");
    setTimeout(() => $("nt-url").focus(), 30);
}

async function onNewTaskConfirm() {
    const url = $("nt-url").value.trim();
    const err = $("nt-error");
    err.textContent = "";
    if (!url) {
        err.textContent = "请输入下载链接";
        return;
    }
    if (!/^https?:\/\//i.test(url)) {
        err.textContent = "链接需以 http:// 或 https:// 开头";
        return;
    }
    const btn = $("nt-ok");
    btn.disabled = true;
    btn.textContent = "探测中…";
    try {
        const info = await api.probeFile(
            url,
            $("nt-user").value.trim(),
            $("nt-pass").value,
            $("nt-cookie").value.trim(),
            $("nt-referer").value.trim()
        );
        state.pending = {
            info,
            auth: {
                username: $("nt-user").value.trim(),
                password: $("nt-pass").value,
                cookie: $("nt-cookie").value.trim(),
                referer: $("nt-referer").value.trim(),
            },
        };
        await fillFileInfo(info);
        closeModal("modal-new-task");
        openModal("modal-file-info");
    } catch (e) {
        err.textContent = errorText(e);
    } finally {
        btn.disabled = false;
        btn.textContent = "确定";
    }
}

function refreshFileType() {
    const name = $("fi-filename").value.trim() || state.pending?.info?.fileName || "";
    const contentType = state.pending?.info?.contentType;
    $("fi-icon").innerHTML = fileIcon(name);
    $("fi-type").textContent = contentType
        ? `${fileType(name)} · ${contentType.split(";")[0]}`
        : fileType(name);
}

async function fillFileInfo(info) {
    // URL 显示真实地址（存在二次跳转时）；来源保留用户提交的原始链接
    $("fi-url").value = info.finalUrl || info.url;
    $("fi-source").value = info.url || "";
    const fileName = info.fileName || "";
    $("fi-filename").value = fileName;
    $("fi-size").textContent = info.totalSize > 0 ? formatSize(info.totalSize) : "未知";
    refreshFileType();

    const opts = state.options;
    const base = opts?.download?.savePath || "";
    let fullPath = joinPath(base, fileName);
    if (fileName && base) {
        try {
            // 目录里已有同名文件时自动改成 alipan_2.jar、alipan_3.jar……
            const resolved = await api.resolveDownloadPath(base, fileName);
            if (resolved) {
                const picked = splitPath(resolved);
                info.fileName = picked.name;
                $("fi-filename").value = picked.name;
                fullPath = resolved;
                refreshFileType();
            }
        } catch (e) {
            // 查询失败时沿用原文件名，后端 Add 会再兜底去重
        }
    }
    $("fi-path").value = fullPath;
    $("fi-category").value = "常规";
}

async function submitFileInfo(startNow) {
    const pending = state.pending;
    if (!pending) {
        closeModal("modal-file-info");
        return;
    }
    const opts = state.options;
    const fileName = $("fi-filename").value.trim() || pending.info.fileName;
    pending.info.fileName = fileName;
    const req = {
        info: pending.info,
        savePath: splitPath($("fi-path").value).dir || opts?.download?.savePath || "",
        category: $("fi-category").value,
        threads: opts?.connection?.defaultThreads || 8,
        taskLimit: 0,
        startNow: !!startNow,
        username: pending.auth.username,
        password: pending.auth.password,
        cookie: pending.auth.cookie,
        referer: pending.auth.referer,
    };
    try {
        await api.addTask(req);
        state.pending = null;
        closeModal("modal-file-info");
        toast(startNow ? "已开始下载" : "已加入下载队列");
        emit("tasks:refresh");
    } catch (e) {
        toast(errorText(e), true);
    }
}

export async function openOptions() {
    try {
        const cfg = await api.getOptions();
        state.options = cfg;
        let autoStart = !!cfg.general.runOnStartup;
        try {
            autoStart = !!(await api.getAutoStart()) || autoStart;
        } catch (e) {
            // 读取系统自启状态失败时回退到配置值
        }
        $("opt-run-on-startup").checked = autoStart;
        $("opt-clipboard").checked = !!cfg.general.monitorClipboard;
        $("opt-tray").checked = !!cfg.general.minimizeToTray;
        $("opt-light-theme").checked = normalizeTheme(cfg.general?.theme) === THEME_LIGHT;

        $("opt-threads").value = cfg.connection.defaultThreads || 8;
        $("opt-global-limit").value = Math.round((cfg.connection.globalLimit || 0) / 1024);
        $("opt-timeout").value = cfg.connection.connectTimeout || 30;
        $("opt-idle-timeout").value = cfg.connection.idleTimeout ?? 30;
        $("opt-retry").value = cfg.connection.retryTimes ?? 3;

        $("opt-start-dialog").checked = !!cfg.download.showStartDialog;
        $("opt-done-dialog").checked = !!cfg.download.showDoneDialog;
        $("opt-ua").value = cfg.download.userAgent || "";
        $("opt-save-path").value = cfg.download.savePath || "";
        $("opt-auto-category").checked = !!cfg.download.autoCategory;

        $("opt-complete-action").value = cfg.complete?.completeAction || "none";
        $("opt-complete-sound").checked = !!cfg.complete?.playSound;
        $("opt-complete-remove").checked = !!cfg.complete?.removeOnDone;

        $("opt-proxy-type").value = cfg.proxy.type || "system";
        $("opt-proxy-proto").value = cfg.proxy.protocol || "http";
        $("opt-proxy-host").value = cfg.proxy.host || "";
        $("opt-proxy-port").value = cfg.proxy.port || 8080;
        $("opt-proxy-user").value = cfg.proxy.username || "";
        $("opt-proxy-pass").value = cfg.proxy.password || "";
        toggleProxyManual();
        openModal("modal-options");
    } catch (e) {
        toast(errorText(e), true);
    }
}

function toggleProxyManual() {
    const manual = $("opt-proxy-type").value === "manual";
    $("proxy-manual").classList.toggle("hidden", !manual);
    refreshProxyStatus();
}

// 实时显示系统代理检测结果。
//
// Windows 的系统代理写在注册表里，之前的实现只读环境变量，
// 导致「浏览器/IDM 走代理、本程序直连」而速度相差数倍。
// 这里把检测结果直接展示出来，避免用户误以为程序在用代理。
async function refreshProxyStatus() {
    const el = $("proxy-status");
    if (!el) return;
    const type = $("opt-proxy-type").value;

    if (type !== "system") {
        el.className = "proxy-status";
        el.textContent = type === "manual"
            ? "手动代理：下载将使用上方填写的代理地址。"
            : "当前不使用代理；访问境外站点可能只有几百 KB/s。";
        return;
    }

    el.className = "proxy-status";
    el.textContent = "正在检测系统代理…";
    try {
        const info = await api.getSystemProxy();
        if (info.source === "system" && info.address) {
            el.className = info.enabled ? "proxy-status ok" : "proxy-status warn";
            el.textContent = info.enabled
                ? `已检测到系统代理：${info.address}（新任务将自动走代理）`
                : `检测到系统代理地址 ${info.address}，但系统开关当前关闭：下载仍会直连。`;
        } else if (info.source === "env" && info.address) {
            el.className = "proxy-status ok";
            el.textContent = `检测到环境变量代理：${info.address}`;
        } else {
            el.className = "proxy-status warn";
            el.textContent = "未检测到系统代理：当前为直连。开启 Clash Verge 的「系统代理」后再新建任务，可大幅提升境外站点速度。";
        }
        if (info.pac) {
            el.textContent += ` （检测到 PAC 脚本 ${info.pac}，暂不支持自动解析，请在代理工具中改用固定端口模式。）`;
        }
    } catch (e) {
        el.className = "proxy-status warn";
        el.textContent = "系统代理检测失败：" + errorText(e);
    }
}

async function saveOptions() {
    const cfg = state.options;
    if (!cfg) return;
    const theme = $("opt-light-theme").checked ? THEME_LIGHT : THEME_DARK;
    cfg.general.runOnStartup = $("opt-run-on-startup").checked;
    cfg.general.monitorClipboard = $("opt-clipboard").checked;
    cfg.general.minimizeToTray = $("opt-tray").checked;

    cfg.connection.defaultThreads = clamp(parseInt($("opt-threads").value, 10) || 8, 1, 32);
    cfg.connection.globalLimit = Math.max(0, parseInt($("opt-global-limit").value, 10) || 0) * 1024;
    cfg.connection.connectTimeout = Math.max(1, parseInt($("opt-timeout").value, 10) || 30);
    cfg.connection.idleTimeout = Math.max(0, parseInt($("opt-idle-timeout").value, 10) || 0);
    cfg.connection.retryTimes = Math.max(0, parseInt($("opt-retry").value, 10) || 0);

    cfg.download.showStartDialog = $("opt-start-dialog").checked;
    cfg.download.showDoneDialog = $("opt-done-dialog").checked;
    cfg.download.userAgent = $("opt-ua").value;
    cfg.download.savePath = $("opt-save-path").value;
    cfg.download.autoCategory = $("opt-auto-category").checked;

    cfg.complete = cfg.complete || {};
    cfg.complete.completeAction = $("opt-complete-action").value;
    cfg.complete.playSound = $("opt-complete-sound").checked;
    cfg.complete.removeOnDone = $("opt-complete-remove").checked;

    cfg.proxy.type = $("opt-proxy-type").value;
    cfg.proxy.protocol = $("opt-proxy-proto").value;
    cfg.proxy.host = $("opt-proxy-host").value;
    cfg.proxy.port = parseInt($("opt-proxy-port").value, 10) || 0;
    cfg.proxy.username = $("opt-proxy-user").value;
    cfg.proxy.password = $("opt-proxy-pass").value;

    // 主题放在副本里提交，保存成功后才写回 state，
    // 这样保存失败时不会把已持久化的主题改丢
    const payload = { ...cfg, general: { ...(cfg.general || {}), theme } };

    try {
        await api.saveOptions(payload);
        cfg.general.theme = theme;
        applyTheme(theme);
        // 窗口底色跟着主题走
        try {
            await api.setTheme(theme);
        } catch (e) {
            console.error(e);
        }
        if (cfg.general.monitorClipboard) {
            await api.startClipboardMonitor();
        } else {
            await api.stopClipboardMonitor();
        }
        try {
            await api.setAutoStart(!!cfg.general.runOnStartup);
        } catch (e) {
            toast("开机自启设置失败: " + errorText(e), true);
        }
        closeModal("modal-options");
        toast("设置已保存");
        emit("options:changed", cfg);
    } catch (e) {
        revertThemePreview();
        toast(errorText(e), true);
    }
}

// revertThemePreview 把主题恢复到上次保存的状态（未保存就关闭设置弹窗时调用）
function revertThemePreview() {
    applyTheme(normalizeTheme(state.options?.general?.theme));
}

export function errorText(e) {
    if (!e) return "未知错误";
    const msg = typeof e === "string" ? e : e.message || String(e);
    return msg.replace(/^Error:\s*/, "");
}

function clamp(v, min, max) {
    return Math.min(max, Math.max(min, v));
}
