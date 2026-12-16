import { state, currentTask, on } from "./store.js";
import { api } from "./api.js";
import { confirmDialog } from "./dialogs.js";
import {
    formatSize,
    formatSpeed,
    formatTime,
    statusText,
    percentOf,
    remainingText,
    toggleRunText,
    runActionKind,
} from "./format.js";

let lastTaskId = null;

const $ = (id) => document.getElementById(id);

export function initDetails() {
    document.querySelectorAll("#detail-tabs .tab").forEach((tab) => {
        tab.addEventListener("click", () => {
            document.querySelectorAll("#detail-tabs .tab").forEach((t) => t.classList.remove("active"));
            tab.classList.add("active");
            document.querySelectorAll(".tab-page").forEach((p) => p.classList.remove("active"));
            const page = document.querySelector(`.tab-page[data-page="${tab.dataset.tab}"]`);
            if (page) page.classList.add("active");
        });
    });

    $("btn-toggle-threads").addEventListener("click", () => {
        state.showThreads = !state.showThreads;
        $("threads-box").classList.toggle("hidden", !state.showThreads);
        $("btn-toggle-threads").textContent = state.showThreads ? "隐藏细节" : "显示细节";
    });

    $("btn-toggle-run").addEventListener("click", async () => {
        const task = currentTask();
        if (!task) return;
        try {
            const kind = runActionKind(task.status);
            if (kind === "pause") {
                await api.pauseTask(task.id);
            } else if (kind === "redownload") {
                const ok = await confirmDialog(
                    "重新下载",
                    "确定要重新下载该任务吗？已下载的文件将被覆盖。",
                    "重新下载"
                );
                if (ok) await api.restartTask(task.id);
            } else {
                await api.startTask(task.id);
            }
        } catch (e) {
            console.error(e);
        }
    });

    $("btn-cancel-task").addEventListener("click", async () => {
        const task = currentTask();
        if (!task) return;
        try {
            await api.cancelTask(task.id);
        } catch (e) {
            console.error(e);
        }
    });

    $("btn-apply-limit").addEventListener("click", async () => {
        const task = currentTask();
        const globalOn = $("global-limit-enabled").checked;
        const globalValue = parseInt($("global-limit-value").value || "0", 10) || 0;
        try {
            if (globalOn) {
                await api.setGlobalLimit(globalValue * 1024);
            } else {
                await api.setGlobalLimit(0);
            }
            if (task) {
                const taskOn = $("task-limit-enabled").checked;
                const taskValue = parseInt($("task-limit-value").value || "0", 10) || 0;
                await api.setTaskLimit(task.id, taskOn ? taskValue * 1024 : 0);
            }
        } catch (e) {
            console.error(e);
        }
    });

    $("btn-apply-complete").addEventListener("click", async () => {
        const task = currentTask();
        if (!task) return;
        try {
            await api.updateTaskOptions(
                task.id,
                $("complete-action").value,
                $("complete-sound").checked,
                $("complete-remove").checked
            );
        } catch (e) {
            console.error(e);
        }
    });

    on("task:update", renderDetails);
    on("task:done", renderDetails);
    on("task:removed", renderDetails);
    on("task:reload", renderDetails);
    on("selection:change", renderDetails);
}

export function renderDetails() {
    const task = currentTask();
    const titleEl = $("detail-title");
    const runBtn = $("btn-toggle-run");

    if (!task) {
        titleEl.textContent = "下载详情";
        $("d-url").textContent = "--";
        $("d-source").textContent = "--";
        $("d-status").textContent = "--";
        $("d-size").textContent = "--";
        $("d-downloaded").textContent = "--";
        $("d-speed").textContent = "--";
        $("d-remaining").textContent = "--";
        $("d-resumable").textContent = "--";
        $("d-progress").style.width = "0%";
        $("d-percent").textContent = "0%";
        $("threads-body").innerHTML = "";
        runBtn.textContent = "开始";
        runBtn.disabled = false;
        runBtn.classList.add("hidden");
        syncDetailsPane();
        return;
    }

    const changed = lastTaskId !== task.id;
    lastTaskId = task.id;

    titleEl.textContent = task.fileName || task.url;
    $("d-url").textContent = task.url;
    // 来源：用户提交的原始链接（下载链接存在二次跳转时，链接显示的是真实地址）
    $("d-source").textContent = task.sourceUrl || task.url;
    $("d-status").textContent = statusText(task.status);
    $("d-size").textContent = task.totalSize > 0 ? formatSize(task.totalSize) : "未知";
    $("d-downloaded").textContent =
        `${formatSize(task.downloaded)} (${percentOf(task).toFixed(1)}%)`;
    $("d-speed").textContent =
        task.status === "done" ? "0 B/s" : formatSpeed(task.speed);
    $("d-remaining").textContent = task.status === "done" ? "0 秒" : remainingText(task);
    $("d-resumable").textContent = task.resumable ? "是" : "否";

    const pct = percentOf(task);
    $("d-progress").style.width = `${pct}%`;
    $("d-percent").textContent = `${pct.toFixed(1)}%`;

    runBtn.textContent = toggleRunText(task.status);
    runBtn.disabled = false;
    runBtn.classList.remove("hidden");

    // 线程列表
    const body = $("threads-body");
    body.innerHTML = "";
    (task.threads || []).forEach((t) => {
        const tr = document.createElement("tr");
        const c1 = document.createElement("td");
        c1.textContent = t.index;
        const c2 = document.createElement("td");
        c2.textContent = formatSize(t.downloaded);
        const c3 = document.createElement("td");
        c3.textContent = threadMessage(t);
        tr.append(c1, c2, c3);
        body.appendChild(tr);
    });

    if (changed) {
        $("complete-action").value = task.completeAction || "none";
        $("complete-sound").checked = !!task.playSound;
        $("complete-remove").checked = !!task.removeOnDone;
        $("task-limit-enabled").checked = !!task.taskLimit;
        $("task-limit-value").value = task.taskLimit ? Math.round(task.taskLimit / 1024) : 0;
    }

    syncDetailsPane();
}

// syncDetailsPane 同步详情抽屉显隐：
// 抽屉以覆盖层形式浮在列表之上，展开/收起不会改变列表宽度；
// 没有选中任务时不展开，选中任务后自动展开；
// 用户主动隐藏过（detailsPaneHidden）时保持收起，直到再次点击任务项。
export function syncDetailsPane() {
    const pane = $("details-pane");
    const visible = !!currentTask() && !state.detailsPaneHidden;
    pane.classList.toggle("open", visible);
    pane.setAttribute("aria-hidden", visible ? "false" : "true");
}

// showDetailsPane 解除隐藏标记：点击任务项时展示该任务详情
export function showDetailsPane() {
    state.detailsPaneHidden = false;
    syncDetailsPane();
}

// setDetailsPaneHidden 用户显式隐藏 / 显示详情面板
export function setDetailsPaneHidden(hidden) {
    state.detailsPaneHidden = hidden;
    syncDetailsPane();
}

function threadMessage(t) {
    const map = {
        get: "发送获取(GET)命令",
        connected: "连接成功",
        receiving: "正在接收数据",
        disconnected: "断开",
        done: "完成",
        failed: "失败",
    };
    const base = map[t.status] || t.status || "";
    return t.message && t.message !== base ? `${base} - ${t.message}` : base;
}
