// 前端渲染冒烟测试：用 jsdom 加载主界面，注入 Wails API 桩函数后校验渲染结果
import { readFileSync } from "node:fs";
import { fileURLToPath } from "node:url";
import { dirname, resolve } from "node:path";
import { build } from "esbuild";
import { JSDOM } from "jsdom";

const here = dirname(fileURLToPath(import.meta.url));
const root = resolve(here, "..");

const tasks = [
    {
        id: "1",
        url: "https://example.com/big.zip",
        sourceUrl: "https://example.com/share/big.zip",
        fileName: "big.zip",
        savePath: "C:/Downloads",
        category: "常规",
        totalSize: 104857600,
        downloaded: 52428800,
        status: "running",
        resumable: true,
        speed: 1572864,
        lastConnect: "2026-12-16T10:00:00Z",
        taskLimit: 0,
        completeAction: "none",
        playSound: false,
        removeOnDone: false,
        threads: [
            { index: 1, start: 0, end: 13107199, downloaded: 13107199, status: "done", message: "完成" },
            { index: 2, start: 13107200, end: 26214399, downloaded: 5242880, status: "receiving", message: "正在接收数据" },
        ],
    },
    {
        id: "2",
        url: "https://example.com/movie.mp4",
        fileName: "movie.mp4",
        savePath: "C:/Downloads",
        category: "视频",
        totalSize: 0,
        downloaded: 0,
        status: "done",
        resumable: false,
        // 模拟迟到的旧速度事件：已完成任务仍必须显示 0 B/s
        speed: 1572864,
        lastConnect: "2026-12-16T09:00:00Z",
        taskLimit: 0,
        completeAction: "none",
        playSound: false,
        removeOnDone: false,
        threads: [],
    },
    {
        id: "3",
        url: "https://example.com/soft.iso",
        fileName: "soft.iso",
        savePath: "C:/Downloads",
        category: "程序",
        totalSize: 1048576,
        downloaded: 524288,
        status: "paused",
        resumable: true,
        speed: 0,
        lastConnect: "2026-12-16T08:00:00Z",
        taskLimit: 0,
        completeAction: "none",
        playSound: false,
        removeOnDone: false,
        threads: [],
    },
];

const options = {
    general: {
        runOnStartup: false,
        monitorClipboard: false,
        minimizeToTray: false,
        showDetailsPane: true,
        theme: "dark",
    },
    connection: { defaultThreads: 8, globalLimit: 0, connectTimeout: 30, retryTimes: 3 },
    download: {
        showStartDialog: true,
        showDoneDialog: true,
        userAgent: "Mozilla/5.0",
        savePath: "C:/Users/test/Downloads",
        autoCategory: false,
        chunkSize: 4194304,
    },
    complete: { completeAction: "none", playSound: false, removeOnDone: false },
    proxy: { type: "system", protocol: "http", host: "", port: 0, username: "", password: "" },
};

const calls = [];
const record = (name) => (...args) => {
    calls.push({ name, args });
    return Promise.resolve(undefined);
};

const app = {
    GetTasks: async () => tasks,
    GetOptions: async () => options,
    GetAppInfo: async () => ({
        version: "0.1.0",
        name: "GDM",
        description: "支持多线程分块下载、断点续传与限速的下载管理器",
        platform: "windows/amd64",
    }),
    GetTaskFilePath: async () => "C:/Downloads/big.zip",
    ProbeFile: async () => ({ url: "https://example.com/a.zip", fileName: "a.zip", totalSize: 1024, resumable: true }),
    AddTask: record("AddTask"),
    StartTask: record("StartTask"),
    PauseTask: record("PauseTask"),
    CancelTask: record("CancelTask"),
    RemoveTask: record("RemoveTask"),
    RestartTask: record("RestartTask"),
    ResolveDownloadPath: async (dir, name) => (dir ? `${dir}/${name}` : name),
    SetTaskLimit: record("SetTaskLimit"),
    SetGlobalLimit: record("SetGlobalLimit"),
    SaveOptions: record("SaveOptions"),
    SetTheme: record("SetTheme"),
    SelectDirectory: async () => "C:/Users/test/Downloads",
    SelectFile: async () => "C:/list.txt",
    SaveFileDialog: async () => "C:/list.txt",
    OpenPath: record("OpenPath"),
    ImportList: async () => [],
    ExportList: record("ExportList"),
    Shutdown: record("Shutdown"),
    StartClipboardMonitor: record("StartClipboardMonitor"),
    StopClipboardMonitor: record("StopClipboardMonitor"),
    SetAutoStart: record("SetAutoStart"),
    GetAutoStart: async () => false,
};

const html = readFileSync(resolve(root, "index.html"), "utf8").replace(
    /<script[^>]*src="\.\/src\/main\.js"[^>]*><\/script>/,
    ""
);

const dom = new JSDOM(html, {
    url: "http://localhost/",
    pretendToBeVisual: true,
    runScripts: "outside-only",
});
const { window } = dom;

window.go = { main: { App: app } };
window.runtime = {
    EventsOn: () => {},
    EventsOnMultiple: () => {},
    EventsOff: () => {},
    EventsOffMultiple: () => {},
    WindowSetTitle: () => {},
    ClipboardGetText: async () => "",
};
window.HTMLMediaElement = class {};
window.AudioContext = undefined;

// 剪贴板桩：记录复制内容，用于校验「单击链接复制」
const copied = [];
Object.defineProperty(window.navigator, "clipboard", {
    value: {
        writeText: async (text) => {
            copied.push(text);
        },
    },
    configurable: true,
});

const result = await build({
    entryPoints: [resolve(root, "src/main.js")],
    bundle: true,
    format: "iife",
    write: false,
    loader: { ".css": "text" },
    logLevel: "error",
});
const code = result.outputFiles[0].text;

window.eval(code);
window.document.dispatchEvent(new window.Event("DOMContentLoaded"));

await new Promise((r) => setTimeout(r, 120));

const $ = (sel) => window.document.querySelector(sel);
const $$ = (sel) => [...window.document.querySelectorAll(sel)];
const failures = [];
const check = (cond, message) => {
    if (!cond) failures.push(message);
};

// 任务列表渲染
const rows = $$("#task-list .trow");
check(rows.length === 3, `任务行数量应为 3，实际 ${rows.length}`);
check(rows.every((row) => row.querySelector(".ft-icon svg")), "任务图标应使用 SVG 渲染");
check(rows[0].textContent.includes("big.zip"), "第一行应显示 big.zip");
check(rows[0].textContent.includes("100.0 MB"), `第一行应显示文件大小，实际 "${rows[0].textContent}"`);
check(rows[0].textContent.includes("下载中"), "第一行状态应为 下载中");
check(rows[0].textContent.includes("1.5 MB/s"), `第一行应显示速度，实际 "${rows[0].textContent}"`);
check(rows[1].textContent.includes("已完成"), "第二行状态应为 已完成");
check(rows[1].textContent.includes("0 B/s"), "已完成任务的速度应显示 0 B/s");
check(rows[2].textContent.includes("已暂停"), "第三行状态应为 已暂停");

// 进度列：显示百分比
check($(".thead .th.progress") !== null, "表头应包含「进度」列");
check($$("#task-list .trow .c-progress").length === 3, "每行都应有进度单元格");
check(
    rows[0].querySelector(".c-progress").textContent === "50%",
    `第一行进度应为 50%，实际 "${rows[0].querySelector(".c-progress").textContent}"`
);
check(
    rows[2].querySelector(".c-progress").textContent === "50%",
    `第三行进度应为 50%，实际 "${rows[2].querySelector(".c-progress").textContent}"`
);
check(
    rows[1].querySelector(".c-progress").textContent === "--",
    "大小未知的任务进度应显示占位符"
);

// 统计栏
check($("#stat-total").textContent === "3", "任务总数应为 3");
check($("#cnt-done").textContent === "1", "已完成数量应为 1");
check($("#cnt-unfinished").textContent === "2", "未完成数量应为 2");

// 详情抽屉：默认没有选中任务，抽屉应处于收起状态
check(!$("#details-pane").classList.contains("open"), "未选中任务时详情抽屉应收起");
check($("#d-url").textContent === "--", "未选中任务时详情链接应为占位符");

// 点击任务行（列表会整体重绘，需重新查询节点）
// 等待时间需大于双击判定窗口：详情抽屉是延迟展开的，
// 同时避免连续两次点击同一行被识别成双击
const clickRow = async (idx) => {
    const row = $$("#task-list .trow")[idx];
    row.dispatchEvent(new window.MouseEvent("click", { bubbles: true }));
    await new Promise((r) => setTimeout(r, 300));
};
const openContextMenu = async (idx) => {
    $$("#task-list .trow")[idx].dispatchEvent(
        new window.MouseEvent("contextmenu", { bubbles: true, clientX: 100, clientY: 100 })
    );
    await new Promise((r) => setTimeout(r, 30));
};
const closeContextMenu = () => {
    window.document.body.dispatchEvent(new window.MouseEvent("click", { bubbles: true }));
};

// 选中任务后详情面板显示并联动
await clickRow(0);
check($("#details-pane").classList.contains("open"), "选中任务后详情抽屉应展开");
check($("#d-url").textContent === "https://example.com/big.zip", "详情面板应显示链接");
check($("#d-size").textContent === "100.0 MB", `详情面板大小错误: ${$("#d-size").textContent}`);
check($("#d-resumable").textContent === "是", "详情面板应显示支持续传");
check($("#d-percent").textContent === "50.0%", `进度百分比错误: ${$("#d-percent").textContent}`);
check($("#btn-toggle-run").textContent === "暂停", "运行中任务按钮应为 暂停");
check(!$("#btn-toggle-run").disabled && !$("#btn-toggle-run").classList.contains("hidden"), "运行中任务按钮应显示且可点击");
check($$("#threads-body tr").length === 2, "线程列表应渲染 2 行");

// 详情抽屉：链接 / 来源支持单击复制
await clickRow(0);
check($("#d-url").textContent === "https://example.com/big.zip", "详情应显示链接");
check($("#d-source").textContent === "https://example.com/share/big.zip", "详情应显示来源链接");
$("#d-url").dispatchEvent(new window.MouseEvent("click", { bubbles: true }));
await new Promise((r) => setTimeout(r, 30));
check(
    copied.includes("https://example.com/big.zip"),
    `单击链接应复制链接地址，实际 ${JSON.stringify(copied)}`
);
$("#d-source").dispatchEvent(new window.MouseEvent("click", { bubbles: true }));
await new Promise((r) => setTimeout(r, 30));
check(
    copied.includes("https://example.com/share/big.zip"),
    `单击来源应复制来源地址，实际 ${JSON.stringify(copied)}`
);

// 选择任务后详情联动
await clickRow(1);
check($("#d-url").textContent === "https://example.com/movie.mp4", "点击后详情应切换任务");
check($("#d-speed").textContent === "0 B/s", "已完成任务详情速度应显示 0 B/s");
check($("#btn-toggle-run").textContent === "重新下载", "已完成任务按钮应显示 重新下载");
check(!$("#btn-toggle-run").disabled && !$("#btn-toggle-run").classList.contains("hidden"), "重新下载按钮应显示且可点击");

await clickRow(2);
check($("#d-url").textContent === "https://example.com/soft.iso", "点击暂停任务后详情应切换");
check($("#btn-toggle-run").textContent === "继续", "已暂停任务按钮应显示 继续");
check(!$("#btn-toggle-run").disabled, "已暂停任务按钮应可点击");

// 右键菜单按状态只保留一个可用运行项，其余操作保留且无置灰项
await openContextMenu(0);
let ctxButtons = $$(".ctxmenu button");
check(ctxButtons[0].textContent === "暂停", "运行中任务右键菜单只应显示 暂停");
closeContextMenu();

await openContextMenu(1);
ctxButtons = $$(".ctxmenu button");
check(ctxButtons[0].textContent === "重新下载", "已完成任务右键菜单应显示 重新下载");
check(ctxButtons.length === 4, `右键菜单应为 4 项，实际 ${ctxButtons.length}`);
check(
    ctxButtons.slice(1).map((b) => b.textContent).join(",") === "打开文件,打开所在目录,删除任务",
    "打开文件/打开所在目录/删除任务应保留"
);
check(ctxButtons.every((b) => !b.disabled), "右键菜单不应出现置灰项");
closeContextMenu();

await openContextMenu(2);
ctxButtons = $$(".ctxmenu button");
check(ctxButtons[0].textContent === "继续", "已暂停任务右键菜单应显示 继续");
check(!ctxButtons.some((b) => b.textContent === "暂停"), "已暂停任务不应显示 暂停");
check(ctxButtons.every((b) => !b.disabled), "右键菜单不应出现置灰项");
closeContextMenu();

// 右键任务列表不展示详情抽屉：右键只弹菜单，抽屉保持收起
await clickRow(0);
check($("#details-pane").classList.contains("open"), "左键选中任务后抽屉应展开");
await openContextMenu(1);
check($$(".ctxmenu button").length === 4, "右键应弹出菜单");
check(!$("#details-pane").classList.contains("open"), "右键任务列表后详情抽屉不应展开");
closeContextMenu();
await clickRow(0);
check($("#details-pane").classList.contains("open"), "右键后再左键点击任务项，抽屉应重新展开");

// 用户关闭详情抽屉后，点击任务项应重新展示该任务详情
$("#details-close").dispatchEvent(new window.MouseEvent("click", { bubbles: true }));
await new Promise((r) => setTimeout(r, 30));
check(!$("#details-pane").classList.contains("open"), "点击关闭后详情抽屉应收起");
await clickRow(0);
check($("#details-pane").classList.contains("open"), "关闭后再点击任务项应重新展示详情抽屉");
check($("#d-url").textContent === "https://example.com/big.zip", "重新展示的应是所点击任务的详情");

// 点击列表空白处：取消任务选中并收起详情抽屉
await clickRow(0);
check($("#details-pane").classList.contains("open"), "点击任务项后详情抽屉应展开");
check($$("#task-list .trow.selected").length === 1, "点击任务项后应有 1 个选中行");
$("#task-list").dispatchEvent(new window.MouseEvent("click", { bubbles: true }));
await new Promise((r) => setTimeout(r, 30));
check(!$("#details-pane").classList.contains("open"), "点击列表空白处后详情抽屉应收起");
check($$("#task-list .trow.selected").length === 0, "点击列表空白处后不应再有选中行");
check($("#d-url").textContent === "--", "取消选中后详情内容应复位");

// 工具栏：开始 / 停止共用一个按钮，没有选中任务时置灰
const tbRun = () => $("#tb-toggle-run");
const tbLabel = () => $("#tb-toggle-run .lbl").textContent;
check(tbRun().disabled, "没有选中任务时工具栏「开始」应置灰");
check(tbLabel() === "开始", "没有选中任务时工具栏按钮文案应为「开始」");

await clickRow(0); // 下载中
check(!tbRun().disabled, "选中任务后工具栏按钮应可用");
check(tbLabel() === "停止", "下载中任务的工具栏按钮应为「停止」");

await clickRow(2); // 已暂停
check(tbLabel() === "继续", "已暂停任务的工具栏按钮应为「继续」");

await clickRow(1); // 已完成
check(tbLabel() === "开始", "已完成任务的工具栏按钮应为「开始」");

// 工具栏按钮的动作：下载中 → 暂停，已暂停 → 开始
const pauseCalls = () => calls.filter((c) => c.name === "PauseTask").length;
const startCalls = () => calls.filter((c) => c.name === "StartTask").length;
await clickRow(0);
tbRun().dispatchEvent(new window.MouseEvent("click", { bubbles: true }));
await new Promise((r) => setTimeout(r, 30));
check(pauseCalls() === 1, `点击「停止」应调用一次 PauseTask，实际 ${pauseCalls()}`);
await clickRow(2);
tbRun().dispatchEvent(new window.MouseEvent("click", { bubbles: true }));
await new Promise((r) => setTimeout(r, 30));
check(startCalls() === 1, `点击「继续」应调用一次 StartTask，实际 ${startCalls()}`);

// 工具栏按钮分组：新建任务 / 开始 / 分割线 / 开始全部、停止全部、删除全部 / 分割线 / 设置
const tbActions = $$(".toolbar .tb-btn").map((b) => b.dataset.action);
check(
    tbActions.join(",") === "new-task,task-toggle-run,start-all,pause-all,task-remove-all,options",
    `工具栏按钮顺序应为 新建任务/开始/开始全部/停止全部/删除全部/设置，实际 ${tbActions.join(",")}`,
);
check($$(".toolbar .tb-sep").length === 2, "工具栏应有 2 条分割线");

// 表格列自适应：可用宽度不足时按优先级隐藏次要列（详情抽屉为覆盖层，不占用列表宽度）
const setTasksWidth = (w) =>
    Object.defineProperty($(".tasks"), "clientWidth", { value: w, configurable: true });

setTasksWidth(560); // 列表可用宽度 560
window.dispatchEvent(new window.Event("resize"));
await new Promise((r) => setTimeout(r, 30));
check(
    $("#table-wrap").classList.contains("lv2"),
    `560px 宽应隐藏速度与最后连接时间列，实际 "${$("#table-wrap").className}"`,
);

setTasksWidth(900);
window.dispatchEvent(new window.Event("resize"));
await new Promise((r) => setTimeout(r, 30));
check(
    $("#table-wrap").classList.contains("lv0"),
    `900px 宽应显示全部列，实际 "${$("#table-wrap").className}"`,
);

setTasksWidth(300); // 列表可用宽度 300
window.dispatchEvent(new window.Event("resize"));
await new Promise((r) => setTimeout(r, 30));
check(
    $("#table-wrap").classList.contains("lv4"),
    `300px 宽应仅保留文件名与状态列，实际 "${$("#table-wrap").className}"`,
);

// 过滤
$$(".side-item").forEach((item) => {
    if (item.dataset.filter === "done") item.dispatchEvent(new window.MouseEvent("click", { bubbles: true }));
});
await new Promise((r) => setTimeout(r, 30));
check($$("#task-list .trow").length === 1, "已完成筛选后应只剩 1 行");
$$(".side-item").forEach((item) => {
    if (item.dataset.filter === "all") item.dispatchEvent(new window.MouseEvent("click", { bubbles: true }));
});
await new Promise((r) => setTimeout(r, 30));

// 菜单打开
$(".menu-title").dispatchEvent(new window.MouseEvent("click", { bubbles: true }));
check($$(".menu.open").length === 1, "点击菜单标题应展开菜单");

// 新建任务弹窗
$('[data-action="new-task"]').dispatchEvent(new window.MouseEvent("click", { bubbles: true }));
await new Promise((r) => setTimeout(r, 30));
check($("#modal-new-task").classList.contains("open"), "新建任务弹窗应打开");

// 设置弹窗
$("#modal-new-task").classList.remove("open");
$('[data-action="options"]').dispatchEvent(new window.MouseEvent("click", { bubbles: true }));
await new Promise((r) => setTimeout(r, 60));
check($("#modal-options").classList.contains("open"), "设置弹窗应打开");
check($("#opt-threads").value === "8", `默认线程数应回填为 8，实际 ${$("#opt-threads").value}`);
check($("#opt-save-path").value === "C:/Users/test/Downloads", "保存位置应回填");

// 完成选项：全局设置在「设置 → 完成」，任务详情不再单独配置
check($("#opt-tabs [data-otab='complete']") !== null, "设置弹窗应包含「完成」Tab");
check($("#opt-complete-action").closest('[data-opage="complete"]') !== null, "完成动作应位于「完成」页");
check($("#opt-complete-action").value === "none", "完成动作应回填为默认值");
check($("#detail-tabs [data-tab='complete']") === null, "任务详情不应再有「下载完成选项」Tab");
check($(".tab-page[data-page='complete']") === null, "任务详情不应再有完成选项页面");

// 限速归位：全局限速在「设置 → 下载」，单任务限速在任务详情
check(
    $("#opt-global-limit").closest('[data-opage="download"]') !== null,
    "全局限速应位于设置弹窗的「下载」页",
);
check(
    $("#opt-global-limit").closest('[data-opage="connection"]') === null,
    "「连接」页不应再包含全局限速",
);
check($("#global-limit-enabled") === null, "任务详情不应再包含全局限速开关");
check($("#task-limit-enabled") !== null, "任务详情应保留单任务限速开关");

// 工具栏只有「设置」入口，没有主题切换按钮
check(
    $('[data-action="toggle-theme"]') === null,
    "工具栏不应再保留主题切换按钮"
);
check(
    $('[data-action="options"]').textContent.includes("设置"),
    "工具栏按钮文案应为「设置」"
);

// 主题：默认暗黑，设置「常规」里可切到白天模式
check(!window.document.documentElement.classList.contains("light"), "默认应为暗黑模式");
check($("#opt-light-theme").checked === false, "白天模式开关默认应关闭");
$("#opt-light-theme").checked = true;
$("#opt-light-theme").dispatchEvent(new window.Event("change", { bubbles: true }));
await new Promise((r) => setTimeout(r, 30));
check(
    window.document.documentElement.classList.contains("light"),
    "打开白天模式开关后应切换到白天模式"
);
$("#opt-complete-action").value = "openFolder";
$("#opt-complete-sound").checked = true;
$("#opt-complete-remove").checked = true;
$("#opt-ok").dispatchEvent(new window.MouseEvent("click", { bubbles: true }));
await new Promise((r) => setTimeout(r, 60));
const savedCfg = calls.filter((c) => c.name === "SaveOptions").pop();
check(
    savedCfg && savedCfg.args[0].general.theme === "light",
    "保存设置后配置里的主题应为 light"
);
check(
    savedCfg?.args[0]?.complete?.completeAction === "openFolder" &&
        savedCfg.args[0].complete.playSound === true &&
        savedCfg.args[0].complete.removeOnDone === true,
    "保存设置后完成选项应写入全局配置的 complete 段"
);
check(!$("#modal-options").classList.contains("open"), "保存后设置弹窗应关闭");

// 双击任务行：按状态执行动作，且不展开详情抽屉
const doubleClickRow = async (idx) => {
    $$("#task-list .trow")[idx].dispatchEvent(new window.MouseEvent("click", { bubbles: true }));
    await new Promise((r) => setTimeout(r, 20));
    $$("#task-list .trow")[idx].dispatchEvent(new window.MouseEvent("click", { bubbles: true }));
    await new Promise((r) => setTimeout(r, 60));
};
const countCalls = (name) => calls.filter((c) => c.name === name).length;

const beforePause = countCalls("PauseTask");
await doubleClickRow(0); // 下载中 → 暂停
check(countCalls("PauseTask") === beforePause + 1, "双击下载中的任务应调用 PauseTask");
check(!$("#details-pane").classList.contains("open"), "双击任务行不应展开详情抽屉");

const beforeStart = countCalls("StartTask");
await doubleClickRow(2); // 已暂停 → 继续
check(countCalls("StartTask") === beforeStart + 1, "双击已暂停的任务应调用 StartTask");
check(!$("#details-pane").classList.contains("open"), "双击任务行不应展开详情抽屉");

await doubleClickRow(1); // 已完成 → 打开文件
check(countCalls("OpenPath") === 1, "双击已完成的任务应打开文件");
check(!$("#details-pane").classList.contains("open"), "双击任务行不应展开详情抽屉");

// 浏览器双击：第二次点击事件的 detail 为 2
const beforePause2 = countCalls("PauseTask");
$$("#task-list .trow")[0].dispatchEvent(new window.MouseEvent("click", { bubbles: true, detail: 2 }));
await new Promise((r) => setTimeout(r, 60));
check(countCalls("PauseTask") === beforePause2 + 1, "detail=2 的第二次点击应触发暂停");
check(!$("#details-pane").classList.contains("open"), "双击任务行不应展开详情抽屉");

// 双击后再单击任务项，详情抽屉仍可正常展开
await clickRow(0);
check($("#details-pane").classList.contains("open"), "双击后再单击任务项应展开详情抽屉");

// 列表刷新不应重建行节点：
// 重建会让鼠标按下与抬起之间的行节点被替换，click 事件的目标退化成列表容器，
// 单击选中失效、双击动作不触发
const rowBefore = $$("#task-list .trow")[0];
await clickRow(0);
check(rowBefore === $$("#task-list .trow")[0], "列表刷新不应重建行节点");

// 行节点在按下与抬起之间丢失时（click 目标退化为列表容器），
// 应按 mousedown 记录的行完成选中，而不是当成点击空白处取消选中
const pressedRow = $$("#task-list .trow")[1];
pressedRow.dispatchEvent(new window.MouseEvent("mousedown", { bubbles: true, button: 0 }));
$("#task-list").dispatchEvent(new window.MouseEvent("click", { bubbles: true }));
await new Promise((r) => setTimeout(r, 30));
check($$("#task-list .trow.selected").length === 1, "行节点丢失时点击仍应选中该行");
check($("#d-url").textContent === "https://example.com/movie.mp4", "应选中鼠标按下的那一行");

// 双击：两次点击之间行节点被替换（第二次 click 目标退化为列表容器）时，动作仍应触发
const beforePause3 = countCalls("PauseTask");
const dblRow = $$("#task-list .trow")[0];
dblRow.dispatchEvent(new window.MouseEvent("mousedown", { bubbles: true, button: 0 }));
dblRow.dispatchEvent(new window.MouseEvent("click", { bubbles: true }));
await new Promise((r) => setTimeout(r, 20));
dblRow.dispatchEvent(new window.MouseEvent("mousedown", { bubbles: true, button: 0 }));
$("#task-list").dispatchEvent(new window.MouseEvent("click", { bubbles: true }));
await new Promise((r) => setTimeout(r, 60));
check(countCalls("PauseTask") === beforePause3 + 1, "第二次点击落在列表容器上时双击动作仍应触发");

if (failures.length) {
    console.error("前端渲染测试失败:");
    failures.forEach((f) => console.error("  - " + f));
    process.exit(1);
}
console.log("前端渲染冒烟测试通过");
