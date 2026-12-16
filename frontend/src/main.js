import "./style.css";
import { api, EventsOn, WindowSetTitle } from "./api.js";
import { state, on, emit, upsertTask, removeTask, taskList, filteredTasks, currentTask, selectedTasks } from "./store.js";
import { formatSize, formatSpeed, formatTime, statusText, percentOf, remainingText, remainingStatsText, fileIcon, runActionKind, toggleRunText, startActionText } from "./format.js";
import { initDialogs, openNewTask, openOptions, toast, confirmDialog } from "./dialogs.js";
import { initDetails, renderDetails, syncDetailsPane, showDetailsPane, setDetailsPaneHidden } from "./details.js";
import { applyTableLayout } from "./layout.js";
import { applyTheme } from "./theme.js";

const $ = (id) => document.getElementById(id);

/* ============================================================
 * 任务列表渲染
 * ========================================================== */
function renderTasks() {
    const list = filteredTasks();
    const container = $("task-list");
    container.innerHTML = "";

    list.forEach((task) => {
        const row = document.createElement("div");
        row.className = "trow" + (state.selected.has(task.id) ? " selected" : "");
        row.dataset.id = task.id;

        // 文件名
        const cFile = document.createElement("div");
        cFile.className = "c-file";
        const icon = document.createElement("span");
        icon.className = "ft-icon";
        icon.innerHTML = fileIcon(task.fileName);
        const nameWrap = document.createElement("div");
        nameWrap.className = "name-wrap";
        nameWrap.style.minWidth = "0";
        const name = document.createElement("div");
        name.className = "fname";
        name.textContent = task.fileName || task.url;
        name.title = task.fileName || task.url;
        const mini = document.createElement("div");
        mini.className = "mini-progress";
        const bar = document.createElement("i");
        bar.style.width = `${percentOf(task)}%`;
        mini.appendChild(bar);
        nameWrap.append(name, mini);
        cFile.append(icon, nameWrap);

        // 大小
        const cSize = document.createElement("div");
        cSize.className = "c-dim c-size";
        cSize.textContent = task.totalSize > 0 ? formatSize(task.totalSize) : "--";

        // 状态
        const cStatus = document.createElement("div");
        cStatus.className = "c-status";
        const badge = document.createElement("span");
        badge.className = `badge ${task.status}`;
        badge.textContent = statusText(task.status);
        badge.title = task.error || "";
        cStatus.appendChild(badge);

        // 剩余时间
        const cRemain = document.createElement("div");
        cRemain.className = "c-dim c-remain";
        cRemain.textContent = remainingText(task);

        // 速度
        const cSpeed = document.createElement("div");
        cSpeed.className = "c-dim c-speed";
        cSpeed.textContent =
            task.status === "done"
                ? "0 B/s"
                : task.status === "running"
                    ? formatSpeed(task.speed)
                    : "--";

        // 最后连接时间
        const cLast = document.createElement("div");
        cLast.className = "c-dim c-last";
        cLast.textContent = formatTime(task.lastConnect);

        row.append(cFile, cSize, cStatus, cRemain, cSpeed, cLast);
        container.appendChild(row);
    });

    $("empty-hint").classList.toggle("hidden", list.length > 0);
    updateStats();
    updateWindowTitle();
    updateToolbar();
}

function updateStats() {
    const all = taskList();
    const running = all.filter((t) => t.status === "running");
    const speed = running.reduce((sum, t) => sum + (t.speed || 0), 0);
    $("stat-total").textContent = String(all.length);
    $("stat-speed").textContent = formatSpeed(speed);
    $("stat-remaining").textContent = remainingStatsText(running);

    $("cnt-all").textContent = String(all.length);
    $("cnt-unfinished").textContent = String(all.filter((t) => t.status !== "done").length);
    $("cnt-done").textContent = String(all.filter((t) => t.status === "done").length);
    $("status-count").textContent = `${running.length} / ${all.length}`;
}

function updateWindowTitle() {
    const task = currentTask();
    if (!task) {
        WindowSetTitle("GDM");
        return;
    }
    WindowSetTitle(`${percentOf(task).toFixed(0)}% ${task.fileName || task.url}`);
}

/* ============================================================
 * 工具栏状态
 * ========================================================== */
// toolbarRunTask 工具栏「开始 / 停止」按钮对应的任务：
// 优先当前聚焦任务（多选时为最后点击的那条），否则取选中集合的第一条
function toolbarRunTask() {
    const selected = selectedTasks();
    if (!selected.length) return null;
    const cur = currentTask();
    if (cur && state.selected.has(cur.id)) return cur;
    return selected[0];
}

// toolbarRunTargets 工具栏「开始 / 停止」按钮作用的任务集合
function toolbarRunTargets() {
    const selected = selectedTasks();
    if (selected.length) return selected;
    const cur = currentTask();
    return cur ? [cur] : [];
}

// updateToolbar 同步工具栏按钮：
// 列表没有选中任务时「开始」按钮置灰；选中后按任务状态显示 开始 / 继续 / 停止
function updateToolbar() {
    const btn = $("tb-toggle-run");
    if (!btn) return;
    const icon = btn.querySelector(".ic");
    const lbl = btn.querySelector(".lbl");
    const task = toolbarRunTask();

    btn.disabled = !task;
    if (!task) {
        if (icon) icon.textContent = "▶";
        if (lbl) lbl.textContent = "开始";
        return;
    }
    if (runActionKind(task.status) === "pause") {
        if (icon) icon.textContent = "❚❚";
        if (lbl) lbl.textContent = "停止";
    } else {
        if (icon) icon.textContent = "▶";
        if (lbl) lbl.textContent = startActionText(task.status);
    }
}

/* ============================================================
 * 选中与右键菜单
 * ========================================================== */
function selectTask(id, evt, opts = {}) {
    if (evt && (evt.ctrlKey || evt.metaKey)) {
        if (state.selected.has(id)) state.selected.delete(id);
        else state.selected.add(id);
    } else if (evt && evt.shiftKey && state.currentId) {
        const ids = taskList().map((t) => t.id);
        const from = ids.indexOf(state.currentId);
        const to = ids.indexOf(id);
        if (from >= 0 && to >= 0) {
            const [a, b] = from < to ? [from, to] : [to, from];
            ids.slice(a, b + 1).forEach((x) => state.selected.add(x));
        }
    } else {
        state.selected.clear();
        state.selected.add(id);
    }
    state.currentId = id;
    emit("selection:change");
    renderTasks();
    if (opts.openDetails === false) return;
    // 点击任务项即展示该任务详情
    showDetailsPane();
    renderDetails();
}

/* ============================================================
 * 列表交互：单击选中 / 双击执行动作
 * ========================================================== */
// 双击判定窗口：同一行两次点击间隔小于该值即视为双击
const DOUBLE_CLICK_DELAY = 250;
let pendingDetails = null; // 待展开详情抽屉的定时器
let lastRowClick = { id: null, time: 0, x: 0, y: 0 };

// cancelPendingDetails 取消待展开的详情抽屉（形成双击或点击空白处时）
function cancelPendingDetails() {
    if (pendingDetails) {
        clearTimeout(pendingDetails);
        pendingDetails = null;
    }
}

// selectTaskQuietly 选中任务但暂不展开详情抽屉：
// 先等一会看是否形成双击，避免双击时抽屉闪现
function selectTaskQuietly(id, evt) {
    const hidden = state.detailsPaneHidden;
    state.detailsPaneHidden = true;
    selectTask(id, evt, { openDetails: false });
    state.detailsPaneHidden = hidden;
}

// openDetailsLater 延迟展开详情抽屉：期间若形成双击则取消
function openDetailsLater() {
    cancelPendingDetails();
    pendingDetails = setTimeout(() => {
        pendingDetails = null;
        if (!currentTask()) return;
        showDetailsPane();
        renderDetails();
    }, DOUBLE_CLICK_DELAY);
}

// runRowAction 双击任务行按状态执行动作：
// 下载中 → 暂停，已暂停 / 等待 / 失败 → 继续，已完成 → 打开文件
async function runRowAction(id) {
    const task = state.tasks.get(id);
    if (!task) return;
    if (task.status === "done") {
        const path = await api.getTaskFilePath(id);
        if (path) await api.openPath(path, false);
        return;
    }
    if (runActionKind(task.status) === "pause") {
        await api.pauseTask(id);
        return;
    }
    await api.startTask(id);
}

// clearSelection 取消选中：清空选中集合与当前任务，
// 列表高亮消失、详情内容复位，详情抽屉随之收起
function clearSelection() {
    if (!state.currentId && state.selected.size === 0) return;
    state.selected.clear();
    state.currentId = null;
    // selection:change 会触发 renderDetails，其中 syncDetailsPane 在没有选中任务时收起抽屉
    emit("selection:change");
    renderTasks();
}

let ctxMenu = null;

function showContextMenu(x, y, taskId) {
    hideContextMenu();
    ctxMenu = document.createElement("div");
    ctxMenu.className = "ctxmenu";
    const task = state.tasks.get(taskId);
    const kind = runActionKind(task?.status);
    // 每个状态只显示一个运行操作，不再展示置灰项：
    // 等待/失败 → 开始，暂停 → 继续，下载中 → 暂停，完成 → 重新下载。
    const items = [
        { label: toggleRunText(task?.status), action: `ctx-${kind}` },
        { label: "打开文件", action: "ctx-open" },
        { label: "打开所在目录", action: "ctx-reveal" },
        { label: "删除任务", action: "ctx-remove" },
    ];
    items.forEach((item) => {
        const btn = document.createElement("button");
        btn.textContent = item.label;
        btn.addEventListener("click", async () => {
            hideContextMenu();
            await handleAction(item.action, taskId);
        });
        ctxMenu.appendChild(btn);
    });
    document.body.appendChild(ctxMenu);
    ctxMenu.style.left = `${Math.min(x, window.innerWidth - 190)}px`;
    ctxMenu.style.top = `${Math.min(y, window.innerHeight - 170)}px`;
}

function hideContextMenu() {
    if (ctxMenu) {
        ctxMenu.remove();
        ctxMenu = null;
    }
}

/* ============================================================
 * 动作处理
 * ========================================================== */
async function handleAction(action, arg) {
    const selected = selectedTasks();
    switch (action) {
        case "new-task":
            openNewTask();
            break;
        case "task-start":
            for (const t of selected.length ? selected : [currentTask()].filter(Boolean)) {
                await api.startTask(t.id);
            }
            break;
        case "task-pause":
            for (const t of selected.length ? selected : [currentTask()].filter(Boolean)) {
                await api.pauseTask(t.id);
            }
            break;
        case "task-toggle-run": {
            // 工具栏「开始 / 停止」共用一个按钮，按选中任务的状态切换行为
            const targets = toolbarRunTargets();
            if (!targets.length) return;
            const primary = toolbarRunTask();
            const kind = primary ? runActionKind(primary.status) : "start";
            if (kind === "pause") {
                for (const t of targets) await api.pauseTask(t.id);
            } else if (kind === "redownload") {
                // 已完成的任务重新开始会覆盖已下载的文件，需要确认
                const ok = await confirmDialog(
                    "重新下载",
                    "确定要重新开始这个任务吗？已下载的文件将被覆盖。",
                    "重新下载"
                );
                if (!ok) return;
                for (const t of targets) await api.restartTask(t.id);
            } else {
                for (const t of targets) await api.startTask(t.id);
            }
            break;
        }
        case "task-pause-all":
            await api.pauseAll();
            break;
        case "start-all":
            await api.startAll();
            break;
        case "pause-all":
            await api.pauseAll();
            break;
        case "restart-all": {
            const ok = await confirmDialog("重新开始", "确定要重新开始所有未完成的下载任务吗？", "重新开始");
            if (!ok) return;
            await api.restartAll();
            break;
        }
        case "task-remove": {
            const targets = selected.length ? selected : [currentTask()].filter(Boolean);
            if (!targets.length) return;
            const ok = await confirmDialog(
                "删除任务",
                `确定要删除选中的 ${targets.length} 个任务吗？`,
                "删除",
                true
            );
            if (!ok) return;
            const deleteFile = $("confirm-delete-file").checked;
            for (const t of targets) {
                await api.removeTask(t.id, deleteFile);
            }
            break;
        }
        case "task-remove-all": {
            const ok = await confirmDialog("删除全部", "确定要清空任务列表吗？", "删除全部", true);
            if (!ok) return;
            await api.clearAll($("confirm-delete-file").checked);
            break;
        }
        case "options":
            await openOptions();
            break;
        case "import-list": {
            const path = await api.selectFile("导入下载列表", state.options?.download?.savePath || "");
            if (!path) return;
            const created = await api.importList(path, false);
            toast(`已导入 ${created.length} 个任务`);
            await refresh();
            break;
        }
        case "export-list": {
            const path = await api.saveFileDialog("导出下载列表", state.options?.download?.savePath || "", "downloads.txt");
            if (!path) return;
            await api.exportList(path);
            toast("下载列表已导出");
            break;
        }
        case "toggle-details": {
            const pane = $("details-pane");
            if (pane.classList.contains("open")) {
                setDetailsPaneHidden(true);
            } else {
                // 显示：需要先有选中任务，否则详情面板没有内容
                if (!currentTask()) {
                    toast("请先选择一个任务");
                    break;
                }
                setDetailsPaneHidden(false);
            }
            break;
        }
        case "refresh":
            await refresh();
            toast("已刷新");
            break;
        case "about": {
            const info = await api.getAppInfo();
            $("about-text").innerHTML =
                `<b>${info.name}</b> v${info.version}<br/>${info.description}<br/>平台: ${info.platform}`;
            document.querySelector("#modal-about").classList.add("open");
            break;
        }
        case "help":
            toast("帮助文档：请查看项目 README.md");
            break;
        case "quit":
            await api.pauseAll();
            window.close();
            break;
        case "ctx-start":
            await api.startTask(arg);
            break;
        case "ctx-pause":
            await api.pauseTask(arg);
            break;
        case "ctx-redownload": {
            const ok = await confirmDialog("重新下载", "确定要重新下载该任务吗？已下载的文件将被覆盖。", "重新下载");
            if (!ok) return;
            await api.restartTask(arg);
            break;
        }
        case "ctx-open": {
            const path = await api.getTaskFilePath(arg);
            if (path) await api.openPath(path, false);
            break;
        }
        case "ctx-reveal": {
            const path = await api.getTaskFilePath(arg);
            if (path) await api.openPath(path, true);
            break;
        }
        case "ctx-remove": {
            const ok = await confirmDialog("删除任务", "确定要删除这个任务吗？", "删除", true);
            if (!ok) return;
            await api.removeTask(arg, $("confirm-delete-file").checked);
            break;
        }
        default:
            break;
    }
}

/* ============================================================
 * 提示音与完成动作
 * ========================================================== */
function playBeep() {
    try {
        const Ctx = window.AudioContext || window.webkitAudioContext;
        if (!Ctx) return;
        const ctx = new Ctx();
        const now = ctx.currentTime;
        [0, 0.18].forEach((offset, idx) => {
            const osc = ctx.createOscillator();
            const gain = ctx.createGain();
            osc.type = "sine";
            osc.frequency.value = idx === 0 ? 880 : 1174;
            gain.gain.setValueAtTime(0.0001, now + offset);
            gain.gain.exponentialRampToValueAtTime(0.25, now + offset + 0.02);
            gain.gain.exponentialRampToValueAtTime(0.0001, now + offset + 0.15);
            osc.connect(gain).connect(ctx.destination);
            osc.start(now + offset);
            osc.stop(now + offset + 0.16);
        });
        setTimeout(() => ctx.close(), 900);
    } catch (e) {
        /* 忽略提示音错误 */
    }
}

async function handleTaskDone(task) {
    if (task.playSound) playBeep();

    const cfg = state.options;
    try {
        if (task.completeAction === "openFile") {
            const path = await api.getTaskFilePath(task.id);
            if (path) await api.openPath(path, false);
        } else if (task.completeAction === "openFolder") {
            const path = await api.getTaskFilePath(task.id);
            if (path) await api.openPath(path, true);
        } else if (task.completeAction === "shutdown") {
            await api.shutdown();
        }
    } catch (e) {
        console.error(e);
    }

    if (cfg && cfg.download.showDoneDialog) {
        toast(`下载完成：${task.fileName}`);
    }
    if (task.removeOnDone) {
        await api.removeTask(task.id, false);
    }
}

/* ============================================================
 * 初始化
 * ========================================================== */
async function refresh() {
    const tasks = await api.getTasks();
    state.tasks.clear();
    state.order = [];
    tasks.forEach(upsertTask);
    // 不自动选中任务：没有选中任务时详情侧边栏保持隐藏
    renderTasks();
    renderDetails();
}

function bindMenus() {
    const menus = $("menus");
    menus.querySelectorAll(".menu-title").forEach((title) => {
        title.addEventListener("click", (e) => {
            e.stopPropagation();
            const menu = title.parentElement;
            const wasOpen = menu.classList.contains("open");
            menus.querySelectorAll(".menu").forEach((m) => m.classList.remove("open"));
            if (!wasOpen) menu.classList.add("open");
        });
    });
    document.addEventListener("click", () => {
        menus.querySelectorAll(".menu").forEach((m) => m.classList.remove("open"));
        hideContextMenu();
    });
    menus.querySelectorAll(".menu-dropdown button").forEach((btn) => {
        btn.addEventListener("click", async (e) => {
            e.stopPropagation();
            const action = btn.dataset.action;
            if (action) await handleAction(action);
        });
    });

    document.querySelectorAll(".toolbar .tb-btn").forEach((btn) => {
        btn.addEventListener("click", async () => {
            const action = btn.dataset.action;
            if (action) await handleAction(action);
        });
    });
}

function bindTaskList() {
    const list = $("task-list");
    list.addEventListener("click", (e) => {
        const row = e.target.closest(".trow");
        const now = Date.now();
        const prev = lastRowClick;
        // 双击判定：
        // 1) 浏览器给出的点击次数（第二次点击 detail 为 2）
        // 2) 同一行短时间内的第二次点击（列表重绘会替换行节点，需按 id 与位置比对）
        const sameSpot = Math.abs((e.clientX || 0) - prev.x) <= 6 && Math.abs((e.clientY || 0) - prev.y) <= 6;
        const withinWindow = now - prev.time < DOUBLE_CLICK_DELAY;
        const isDouble =
            e.detail >= 2 ||
            (prev.id && withinWindow && (row?.dataset.id === prev.id || (!row && sameSpot)));

        if (!row) {
            if (isDouble) {
                // 双击的第二次点击落在空白处（列表重绘所致）：忽略，不取消选中
                lastRowClick = { id: null, time: 0, x: 0, y: 0 };
                return;
            }
            // 点击列表空白处：取消任务选中并收起详情抽屉
            cancelPendingDetails();
            lastRowClick = { id: null, time: now, x: e.clientX || 0, y: e.clientY || 0 };
            clearSelection();
            return;
        }

        const id = row.dataset.id;
        lastRowClick = { id, time: now, x: e.clientX || 0, y: e.clientY || 0 };
        cancelPendingDetails();

        if (isDouble) {
            // 双击：不展开详情抽屉，按任务状态直接执行动作
            lastRowClick = { id: null, time: 0, x: 0, y: 0 }; // 重置，避免第三次点击再次触发
            selectTaskQuietly(id, e);
            setDetailsPaneHidden(true);
            runRowAction(id);
            return;
        }
        if ($("details-pane").classList.contains("open")) {
            // 抽屉已展开：立即切换详情内容
            selectTask(id, e);
            return;
        }
        // 抽屉未展开：稍候再展开，期间若形成双击则取消
        selectTaskQuietly(id, e);
        openDetailsLater();
    });
    list.addEventListener("contextmenu", (e) => {
        const row = e.target.closest(".trow");
        if (!row) return;
        e.preventDefault();
        if (!state.selected.has(row.dataset.id)) {
            state.selected.clear();
            state.selected.add(row.dataset.id);
            state.currentId = row.dataset.id;
            renderTasks();
        }
        // 右键只弹菜单，不展示详情抽屉：
        // 置为隐藏，避免后续任务刷新把抽屉带出来（再次左键点击任务项仍会展开）
        cancelPendingDetails();
        setDetailsPaneHidden(true);
        showContextMenu(e.clientX, e.clientY, row.dataset.id);
    });

    document.querySelectorAll(".side-item").forEach((item) => {
        item.addEventListener("click", () => {
            document.querySelectorAll(".side-item").forEach((i) => i.classList.remove("active"));
            item.classList.add("active");
            state.filter = item.dataset.filter;
            renderTasks();
        });
    });

    $("details-close").addEventListener("click", () => {
        cancelPendingDetails();
        setDetailsPaneHidden(true);
    });
}

function bindShortcuts() {
    document.addEventListener("keydown", (e) => {
        if (e.ctrlKey || e.metaKey) {
            if (e.key === "n") {
                e.preventDefault();
                openNewTask();
            } else if (e.key === "o") {
                e.preventDefault();
                handleAction("import-list");
            } else if (e.key === "s") {
                e.preventDefault();
                handleAction("export-list");
            }
        } else if (e.key === "Delete") {
            handleAction("task-remove");
        } else if (e.key === "F5") {
            e.preventDefault();
            handleAction("refresh");
        }
    });
}

function bindEvents() {
    EventsOn("task:update", (list) => {
        (list || []).forEach(upsertTask);
        renderTasks();
        renderDetails();
    });

    EventsOn("task:reload", (list) => {
        (list || []).forEach(upsertTask);
        renderTasks();
        renderDetails();
    });

    EventsOn("task:done", (task) => {
        if (task) {
            upsertTask(task);
            renderTasks();
            renderDetails();
            handleTaskDone(task);
        }
    });

    EventsOn("task:removed", (id) => {
        removeTask(id);
        renderTasks();
        renderDetails();
    });

    EventsOn("clipboard:link", async (url) => {
        const ok = await confirmDialog("检测到下载链接", `剪贴板中发现链接：\n${url}\n是否立即下载？`, "下载");
        if (ok) {
            $("nt-url").value = url;
            document.querySelector("#modal-new-task").classList.add("open");
        }
    });

    on("tasks:refresh", () => refresh());
    on("options:changed", () => {
        const path = state.options?.download?.savePath || "";
        $("save-path").textContent = path || "--";
        $("save-path").title = path;
    });
}

async function init() {
    initDialogs();
    initDetails();
    bindMenus();
    bindTaskList();
    bindShortcuts();
    bindEvents();

    try {
        state.options = await api.getOptions();
        $("save-path").textContent = state.options?.download?.savePath || "--";
        $("save-path").title = state.options?.download?.savePath || "";
        // 恢复上次保存的主题（默认暗黑）
        applyTheme(state.options?.general?.theme);
    } catch (e) {
        console.error(e);
    }

    await refresh();

    // 未选中任务时详情侧边栏隐藏
    syncDetailsPane();

    // 窗口尺寸变化会改变列表可用宽度，需要重新计算列档位
    window.addEventListener("resize", applyTableLayout);
    applyTableLayout();
}

document.addEventListener("DOMContentLoaded", init);
