export namespace bilibili {
	
	export class PageInfo {
	    page: number;
	    title: string;
	    cid: number;
	    duration: number;
	
	    static createFrom(source: any = {}) {
	        return new PageInfo(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.page = source["page"];
	        this.title = source["title"];
	        this.cid = source["cid"];
	        this.duration = source["duration"];
	    }
	}
	export class Target {
	    kind: string;
	    bvid: string;
	    aid: number;
	    epId: number;
	    ssId: number;
	    page: number;
	
	    static createFrom(source: any = {}) {
	        return new Target(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.kind = source["kind"];
	        this.bvid = source["bvid"];
	        this.aid = source["aid"];
	        this.epId = source["epId"];
	        this.ssId = source["ssId"];
	        this.page = source["page"];
	    }
	}
	export class Resolved {
	    target?: Target;
	    title: string;
	    cover: string;
	    duration: number;
	    owner: string;
	    ownerFace: string;
	    pages: PageInfo[];
	    qualities: number[];
	    login: boolean;
	    uname: string;
	    face: string;
	    vip: boolean;
	    vipLabel: string;
	    currentPage: number;
	    cid: number;
	
	    static createFrom(source: any = {}) {
	        return new Resolved(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.target = this.convertValues(source["target"], Target);
	        this.title = source["title"];
	        this.cover = source["cover"];
	        this.duration = source["duration"];
	        this.owner = source["owner"];
	        this.ownerFace = source["ownerFace"];
	        this.pages = this.convertValues(source["pages"], PageInfo);
	        this.qualities = source["qualities"];
	        this.login = source["login"];
	        this.uname = source["uname"];
	        this.face = source["face"];
	        this.vip = source["vip"];
	        this.vipLabel = source["vipLabel"];
	        this.currentPage = source["currentPage"];
	        this.cid = source["cid"];
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}

}

export namespace config {
	
	export class CompleteConfig {
	    completeAction: string;
	    playSound: boolean;
	    removeOnDone: boolean;
	
	    static createFrom(source: any = {}) {
	        return new CompleteConfig(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.completeAction = source["completeAction"];
	        this.playSound = source["playSound"];
	        this.removeOnDone = source["removeOnDone"];
	    }
	}
	export class YoutubeConfig {
	    toolsDir: string;
	    preferredQuality: string;
	    extraArgs: string;
	    cookiesFile: string;
	    ffmpegPath: string;
	
	    static createFrom(source: any = {}) {
	        return new YoutubeConfig(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.toolsDir = source["toolsDir"];
	        this.preferredQuality = source["preferredQuality"];
	        this.extraArgs = source["extraArgs"];
	        this.cookiesFile = source["cookiesFile"];
	        this.ffmpegPath = source["ffmpegPath"];
	    }
	}
	export class ProxyConfig {
	    type: string;
	    protocol: string;
	    host: string;
	    port: number;
	    username: string;
	    password: string;
	
	    static createFrom(source: any = {}) {
	        return new ProxyConfig(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.type = source["type"];
	        this.protocol = source["protocol"];
	        this.host = source["host"];
	        this.port = source["port"];
	        this.username = source["username"];
	        this.password = source["password"];
	    }
	}
	export class DownloadConfig {
	    showStartDialog: boolean;
	    showDoneDialog: boolean;
	    userAgent: string;
	    savePath: string;
	    autoCategory: boolean;
	    chunkSize: number;
	
	    static createFrom(source: any = {}) {
	        return new DownloadConfig(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.showStartDialog = source["showStartDialog"];
	        this.showDoneDialog = source["showDoneDialog"];
	        this.userAgent = source["userAgent"];
	        this.savePath = source["savePath"];
	        this.autoCategory = source["autoCategory"];
	        this.chunkSize = source["chunkSize"];
	    }
	}
	export class ConnectionConfig {
	    defaultThreads: number;
	    globalLimit: number;
	    connectTimeout: number;
	    retryTimes: number;
	    idleTimeout: number;
	
	    static createFrom(source: any = {}) {
	        return new ConnectionConfig(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.defaultThreads = source["defaultThreads"];
	        this.globalLimit = source["globalLimit"];
	        this.connectTimeout = source["connectTimeout"];
	        this.retryTimes = source["retryTimes"];
	        this.idleTimeout = source["idleTimeout"];
	    }
	}
	export class GeneralConfig {
	    runOnStartup: boolean;
	    monitorClipboard: boolean;
	    minimizeToTray: boolean;
	    showDetailsPane: boolean;
	    theme: string;
	
	    static createFrom(source: any = {}) {
	        return new GeneralConfig(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.runOnStartup = source["runOnStartup"];
	        this.monitorClipboard = source["monitorClipboard"];
	        this.minimizeToTray = source["minimizeToTray"];
	        this.showDetailsPane = source["showDetailsPane"];
	        this.theme = source["theme"];
	    }
	}
	export class Config {
	    general: GeneralConfig;
	    connection: ConnectionConfig;
	    download: DownloadConfig;
	    complete: CompleteConfig;
	    proxy: ProxyConfig;
	    youtube: YoutubeConfig;
	
	    static createFrom(source: any = {}) {
	        return new Config(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.general = this.convertValues(source["general"], GeneralConfig);
	        this.connection = this.convertValues(source["connection"], ConnectionConfig);
	        this.download = this.convertValues(source["download"], DownloadConfig);
	        this.complete = this.convertValues(source["complete"], CompleteConfig);
	        this.proxy = this.convertValues(source["proxy"], ProxyConfig);
	        this.youtube = this.convertValues(source["youtube"], YoutubeConfig);
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	
	
	
	

}

export namespace main {
	
	export class BiliAccount {
	    login: boolean;
	    uname: string;
	    face: string;
	    vip: boolean;
	    vipLabel: string;
	
	    static createFrom(source: any = {}) {
	        return new BiliAccount(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.login = source["login"];
	        this.uname = source["uname"];
	        this.face = source["face"];
	        this.vip = source["vip"];
	        this.vipLabel = source["vipLabel"];
	    }
	}
	export class BiliLoginStatus {
	    status: number;
	    message: string;
	    success: boolean;
	    account?: BiliAccount;
	
	    static createFrom(source: any = {}) {
	        return new BiliLoginStatus(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.status = source["status"];
	        this.message = source["message"];
	        this.success = source["success"];
	        this.account = this.convertValues(source["account"], BiliAccount);
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class BiliQR {
	    key: string;
	    url: string;
	    image: string;
	
	    static createFrom(source: any = {}) {
	        return new BiliQR(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.key = source["key"];
	        this.url = source["url"];
	        this.image = source["image"];
	    }
	}

}

export namespace models {
	
	export class FilePart {
	    url: string;
	    remoteStart: number;
	    remoteEnd: number;
	    fileStart: number;
	    size: number;
	
	    static createFrom(source: any = {}) {
	        return new FilePart(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.url = source["url"];
	        this.remoteStart = source["remoteStart"];
	        this.remoteEnd = source["remoteEnd"];
	        this.fileStart = source["fileStart"];
	        this.size = source["size"];
	    }
	}
	export class FileInfo {
	    url: string;
	    finalUrl: string;
	    fileName: string;
	    contentType: string;
	    totalSize: number;
	    resumable: boolean;
	    ext: string;
	    etag: string;
	    lastModified: string;
	    acceptRanges: string;
	    parts?: FilePart[];
	    dataOffset?: number;
	    prefixData?: string;
	    resolver?: string;
	    resolverData?: string;
	    userAgent?: string;
	    note?: string;
	
	    static createFrom(source: any = {}) {
	        return new FileInfo(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.url = source["url"];
	        this.finalUrl = source["finalUrl"];
	        this.fileName = source["fileName"];
	        this.contentType = source["contentType"];
	        this.totalSize = source["totalSize"];
	        this.resumable = source["resumable"];
	        this.ext = source["ext"];
	        this.etag = source["etag"];
	        this.lastModified = source["lastModified"];
	        this.acceptRanges = source["acceptRanges"];
	        this.parts = this.convertValues(source["parts"], FilePart);
	        this.dataOffset = source["dataOffset"];
	        this.prefixData = source["prefixData"];
	        this.resolver = source["resolver"];
	        this.resolverData = source["resolverData"];
	        this.userAgent = source["userAgent"];
	        this.note = source["note"];
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	
	export class SystemProxyInfo {
	    enabled: boolean;
	    address: string;
	    bypass: string;
	    pac: string;
	    source: string;
	
	    static createFrom(source: any = {}) {
	        return new SystemProxyInfo(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.enabled = source["enabled"];
	        this.address = source["address"];
	        this.bypass = source["bypass"];
	        this.pac = source["pac"];
	        this.source = source["source"];
	    }
	}
	export class Thread {
	    index: number;
	    start: number;
	    end: number;
	    downloaded: number;
	    status: string;
	    message?: string;
	
	    static createFrom(source: any = {}) {
	        return new Thread(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.index = source["index"];
	        this.start = source["start"];
	        this.end = source["end"];
	        this.downloaded = source["downloaded"];
	        this.status = source["status"];
	        this.message = source["message"];
	    }
	}
	export class Task {
	    id: string;
	    url: string;
	    fileName: string;
	    savePath: string;
	    category: string;
	    totalSize: number;
	    downloaded: number;
	    status: string;
	    resumable: boolean;
	    speed: number;
	    // Go type: time
	    lastConnect: any;
	    threads: Thread[];
	    chunkSize?: number;
	    chunkCount?: number;
	    chunkBitmap?: string;
	    // Go type: time
	    createdAt: any;
	    // Go type: time
	    finishedAt: any;
	    error: string;
	    contentType: string;
	    etag: string;
	    taskLimit: number;
	    completeAction: string;
	    playSound: boolean;
	    removeOnDone: boolean;
	    userAgent?: string;
	    sourceUrl?: string;
	    parts?: FilePart[];
	    dataOffset?: number;
	    prefixData?: string;
	    resolver?: string;
	    resolverData?: string;
	
	    static createFrom(source: any = {}) {
	        return new Task(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.url = source["url"];
	        this.fileName = source["fileName"];
	        this.savePath = source["savePath"];
	        this.category = source["category"];
	        this.totalSize = source["totalSize"];
	        this.downloaded = source["downloaded"];
	        this.status = source["status"];
	        this.resumable = source["resumable"];
	        this.speed = source["speed"];
	        this.lastConnect = this.convertValues(source["lastConnect"], null);
	        this.threads = this.convertValues(source["threads"], Thread);
	        this.chunkSize = source["chunkSize"];
	        this.chunkCount = source["chunkCount"];
	        this.chunkBitmap = source["chunkBitmap"];
	        this.createdAt = this.convertValues(source["createdAt"], null);
	        this.finishedAt = this.convertValues(source["finishedAt"], null);
	        this.error = source["error"];
	        this.contentType = source["contentType"];
	        this.etag = source["etag"];
	        this.taskLimit = source["taskLimit"];
	        this.completeAction = source["completeAction"];
	        this.playSound = source["playSound"];
	        this.removeOnDone = source["removeOnDone"];
	        this.userAgent = source["userAgent"];
	        this.sourceUrl = source["sourceUrl"];
	        this.parts = this.convertValues(source["parts"], FilePart);
	        this.dataOffset = source["dataOffset"];
	        this.prefixData = source["prefixData"];
	        this.resolver = source["resolver"];
	        this.resolverData = source["resolverData"];
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class TaskRequest {
	    info: FileInfo;
	    savePath: string;
	    category: string;
	    threads: number;
	    taskLimit: number;
	    completeAction: string;
	    playSound: boolean;
	    removeOnDone: boolean;
	    startNow: boolean;
	    username: string;
	    password: string;
	    cookie: string;
	    referer: string;
	
	    static createFrom(source: any = {}) {
	        return new TaskRequest(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.info = this.convertValues(source["info"], FileInfo);
	        this.savePath = source["savePath"];
	        this.category = source["category"];
	        this.threads = source["threads"];
	        this.taskLimit = source["taskLimit"];
	        this.completeAction = source["completeAction"];
	        this.playSound = source["playSound"];
	        this.removeOnDone = source["removeOnDone"];
	        this.startNow = source["startNow"];
	        this.username = source["username"];
	        this.password = source["password"];
	        this.cookie = source["cookie"];
	        this.referer = source["referer"];
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}

}

export namespace youtube {
	
	export class CookieStatus {
	    path: string;
	    exists: boolean;
	    valid: boolean;
	    count: number;
	    message: string;
	
	    static createFrom(source: any = {}) {
	        return new CookieStatus(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.path = source["path"];
	        this.exists = source["exists"];
	        this.valid = source["valid"];
	        this.count = source["count"];
	        this.message = source["message"];
	    }
	}
	export class Deps {
	    toolsDir: string;
	    ytDlpPath: string;
	    ytDlpVersion: string;
	    ytDlpReady: boolean;
	    runtimePath: string;
	    runtimeKind: string;
	    runtimeVersion: string;
	    runtimeReady: boolean;
	    runtimeBundled: boolean;
	    ffmpegPath: string;
	    ffmpegVersion: string;
	    ffmpegReady: boolean;
	    proxy: string;
	    ready: boolean;
	    message: string;
	
	    static createFrom(source: any = {}) {
	        return new Deps(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.toolsDir = source["toolsDir"];
	        this.ytDlpPath = source["ytDlpPath"];
	        this.ytDlpVersion = source["ytDlpVersion"];
	        this.ytDlpReady = source["ytDlpReady"];
	        this.runtimePath = source["runtimePath"];
	        this.runtimeKind = source["runtimeKind"];
	        this.runtimeVersion = source["runtimeVersion"];
	        this.runtimeReady = source["runtimeReady"];
	        this.runtimeBundled = source["runtimeBundled"];
	        this.ffmpegPath = source["ffmpegPath"];
	        this.ffmpegVersion = source["ffmpegVersion"];
	        this.ffmpegReady = source["ffmpegReady"];
	        this.proxy = source["proxy"];
	        this.ready = source["ready"];
	        this.message = source["message"];
	    }
	}
	export class Quality {
	    label: string;
	    height: number;
	    fps: number;
	    videoId: string;
	    audioId: string;
	    size: number;
	    vCodec: string;
	    aCodec: string;
	    ext: string;
	    audioExt?: string;
	    codec?: string;
	    needsFfmpeg?: boolean;
	
	    static createFrom(source: any = {}) {
	        return new Quality(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.label = source["label"];
	        this.height = source["height"];
	        this.fps = source["fps"];
	        this.videoId = source["videoId"];
	        this.audioId = source["audioId"];
	        this.size = source["size"];
	        this.vCodec = source["vCodec"];
	        this.aCodec = source["aCodec"];
	        this.ext = source["ext"];
	        this.audioExt = source["audioExt"];
	        this.codec = source["codec"];
	        this.needsFfmpeg = source["needsFfmpeg"];
	    }
	}
	export class Info {
	    id: string;
	    title: string;
	    duration: number;
	    uploader: string;
	    thumbnail: string;
	    webpageUrl: string;
	    qualities: Quality[];
	    audioOnly?: Quality;
	
	    static createFrom(source: any = {}) {
	        return new Info(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.title = source["title"];
	        this.duration = source["duration"];
	        this.uploader = source["uploader"];
	        this.thumbnail = source["thumbnail"];
	        this.webpageUrl = source["webpageUrl"];
	        this.qualities = this.convertValues(source["qualities"], Quality);
	        this.audioOnly = this.convertValues(source["audioOnly"], Quality);
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}

}

