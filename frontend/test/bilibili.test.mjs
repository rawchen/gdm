// Bilibili 页签的前端交互测试：加载主界面后模拟解析、登录与创建任务
import { readFileSync } from "node:fs";
import { fileURLToPath } from "node:url";
import { dirname, resolve } from "node:path";
import { build } from "esbuild";
import { JSDOM } from "jsdom";

const here = dirname(fileURLToPath(import.meta.url));
const root = resolve(here, "..");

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

// 解析接口返回的数据
const parsed = {
    target: { kind: "video", bvid: "BV1GJ411x7h7", aid: 0, epId: 0, ssId: 0, page: 1 },
    title: "测试视频标题",
    cover: "",
    duration: 125,
    owner: "测试UP主",
    ownerFace: "",
    pages: [
        { page: 1, title: "第一P", cid: 100, duration: 125 },
        { page: 2, title: "第二P", cid: 101, duration: 60 },
    ],
    qualities: [120, 80, 64, 32, 16],
    login: true,
    uname: "tester",
    face: "",
    vip: true,
    vipLabel: "大会员",
    currentPage: 1,
    cid: 100,
};

const calls = [];
const record = (name) => (...args) => {
    calls.push({ name, args });
    return Promise.resolve(undefined);
};

const app = {
    GetTasks: async () => [],
    GetOptions: async () => options,
    GetAppInfo: async () => ({ version: "0.1.0", name: "GDM", description: "", platform: "windows/amd64" }),
    GetTaskFilePath: async () => "",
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

    // ---- Bilibili ----
    BiliAccount: async () => ({ login: true, uname: "tester", face: "", vip: true, vipLabel: "大会员" }),
    BiliParse: async () => parsed,
    BiliBuildPlan: async () => ({
        url: "https://cn.bilivideo.com/video.m4s",
        fileName: "测试视频标题_4K 超清.mp4",
        totalSize: 123456,
        resumable: true,
    }),
    BiliGenerateQR: async () => ({ key: "qr-key", url: "https://passport.bilibili.com/qr", image: "iVBORw0KGgo=" }),
    BiliPollQR: async () => ({ status: 86101, message: "等待扫码", success: false, account: null }),
    BiliLogout: record("BiliLogout"),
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

const result = await build({
    entryPoints: [resolve(root, "src/main.js")],
    bundle: true,
    format: "iife",
    write: false,
    loader: { ".css": "text" },
    logLevel: "error",
});
window.eval(result.outputFiles[0].text);
window.document.dispatchEvent(new window.Event("DOMContentLoaded"));
await new Promise((r) => setTimeout(r, 150));

const $ = (sel) => window.document.querySelector(sel);
const $$ = (sel) => [...window.document.querySelectorAll(sel)];
const failures = [];
const check = (cond, message) => {
    if (!cond) failures.push(message);
};

// 页签结构
const tabs = $$("#nt-tabs .tab");
check(tabs.length === 3, `新建任务应有 3 个页签，实际 ${tabs.length}`);
check(
    tabs.map((t) => t.textContent.trim()).join(",") === "通用,Bilibili,YouTube",
    `页签名称应为 通用,Bilibili,YouTube，实际 ${tabs.map((t) => t.textContent.trim()).join(",")}`
);
check($('.nt-page[data-npage="general"]').classList.contains("active"), "默认应停在通用页");
check(!$('.nt-page[data-npage="bilibili"]').classList.contains("active"), "默认不应显示 Bilibili 页");

// Ctrl+N 打开新建任务弹窗
window.document.dispatchEvent(
    new window.KeyboardEvent("keydown", { key: "n", ctrlKey: true, bubbles: true })
);
await new Promise((r) => setTimeout(r, 120));
check($("#modal-new-task").classList.contains("open"), "Ctrl+N 应打开新建任务弹窗");

// 切到 Bilibili 页
const biliTab = tabs.find((t) => t.dataset.ntab === "bilibili");
biliTab.dispatchEvent(new window.MouseEvent("click", { bubbles: true }));
await new Promise((r) => setTimeout(r, 60));
check($('.nt-page[data-npage="bilibili"]').classList.contains("active"), "点击后应显示 Bilibili 页");
check(!$('.nt-page[data-npage="general"]').classList.contains("active"), "通用页应已隐藏");

// 登录状态
await new Promise((r) => setTimeout(r, 120));
check($("#bili-account").textContent.includes("tester"), `顶部应显示登录用户名，实际 "${$("#bili-account").textContent}"`);

// 解析
$("#bili-url").value = "https://www.bilibili.com/video/BV1GJ411x7h7";
$("#bili-parse").dispatchEvent(new window.MouseEvent("click", { bubbles: true }));
await new Promise((r) => setTimeout(r, 250));
check(!$("#bili-result").classList.contains("hidden"), "解析成功后应显示结果区域");
check($("#bili-error").textContent === "", `解析不应有错误，实际 "${$("#bili-error").textContent}"`);
check($("#bili-title").textContent === "测试视频标题", `应显示标题，实际 "${$("#bili-title").textContent}"`);
check($("#bili-sub").textContent.includes("测试UP主"), "应显示 UP 主名称");
check($("#bili-sub").textContent.includes("2:05"), `应显示时长，实际 "${$("#bili-sub").textContent}"`);
check($$("#bili-page option").length === 2, `应有 2 个分 P，实际 ${$$("#bili-page option").length}`);
check($$("#bili-quality option").length === 5, `应有 5 档清晰度，实际 ${$$("#bili-quality option").length}`);
check(
    $("#bili-quality option").textContent.includes("4K"),
    `最高清晰度应为 4K，实际 "${$("#bili-quality option").textContent}"`
);
check($("#bili-hint").textContent.includes("已登录"), "已登录时应提示可使用高画质");

// 提交任务
$("#nt-ok").dispatchEvent(new window.MouseEvent("click", { bubbles: true }));
await new Promise((r) => setTimeout(r, 250));
check($("#modal-file-info").classList.contains("open"), "解析成功后应弹出文件信息页");
check(
    $("#fi-filename").value === "测试视频标题_4K 超清.mp4",
    `文件名应来自后端，实际 "${$("#fi-filename").value}"`
);

window.close();

if (failures.length) {
    console.error("Bilibili 页签测试失败:");
    failures.forEach((f) => console.error("  - " + f));
    process.exit(1);
}
console.log("Bilibili 页签测试通过");
