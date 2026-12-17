import * as App from "../wailsjs/go/main/App.js";
import { EventsOn, WindowSetTitle } from "../wailsjs/runtime/runtime.js";

export const api = {
    getTasks: () => App.GetTasks(),
    probeFile: (url, username, password, cookie, referer) =>
        App.ProbeFile(url, username, password, cookie, referer),
    addTask: (req) => App.AddTask(req),
    startTask: (id) => App.StartTask(id),
    pauseTask: (id) => App.PauseTask(id),
    cancelTask: (id) => App.CancelTask(id),
    removeTask: (id, deleteFile) => App.RemoveTask(id, deleteFile),
    restartTask: (id) => App.RestartTask(id),
    resolveDownloadPath: (savePath, fileName) => App.ResolveDownloadPath(savePath, fileName),
    startAll: () => App.StartAll(),
    pauseAll: () => App.PauseAll(),
    restartAll: () => App.RestartAll(),
    clearAll: (deleteFiles) => App.ClearAll(deleteFiles),
    setTaskLimit: (id, rate) => App.SetTaskLimit(id, rate),
    setGlobalLimit: (rate) => App.SetGlobalLimit(rate),
    getTaskFilePath: (id) => App.GetTaskFilePath(id),
    getOptions: () => App.GetOptions(),
    getSystemProxy: () => App.GetSystemProxy(),
    saveOptions: (cfg) => App.SaveOptions(cfg),
    setTheme: (theme) => App.SetTheme(theme),
    selectDirectory: (dir) => App.SelectDirectory(dir),
    selectFile: (title, dir) => App.SelectFile(title, dir),
    selectCookieFile: (dir) => App.SelectCookieFile(dir),
    saveFileDialog: (title, dir, name) => App.SaveFileDialog(title, dir, name),
    openPath: (path, reveal) => App.OpenPath(path, reveal),
    shutdown: () => App.Shutdown(),
    importList: (path, startNow) => App.ImportList(path, startNow),
    exportList: (path) => App.ExportList(path),
    startClipboardMonitor: () => App.StartClipboardMonitor(),
    stopClipboardMonitor: () => App.StopClipboardMonitor(),
    getAppInfo: () => App.GetAppInfo(),
    setAutoStart: (enabled) => App.SetAutoStart(enabled),
    getAutoStart: () => App.GetAutoStart(),

    // ---- Bilibili ----
    biliGenerateQR: () => App.BiliGenerateQR(),
    biliPollQR: (key) => App.BiliPollQR(key),
    biliLogout: () => App.BiliLogout(),
    biliAccount: () => App.BiliAccount(),
    biliParse: (url, page) => App.BiliParse(url, page),
    biliBuildPlan: (url, page, qn) => App.BiliBuildPlan(url, page, qn),

    // ---- YouTube ----
    youtubeKernelStatus: () => App.YoutubeKernelStatus(),
    youtubeInstallKernel: () => App.YoutubeInstallKernel(),
    youtubeCookieStatus: (path) => App.YoutubeCookieStatus(path),
    youtubeParse: (url) => App.YoutubeParse(url),
    youtubeBuildPlan: (url, quality) => App.YoutubeBuildPlan(url, quality),
};

export { EventsOn, WindowSetTitle };
