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

export namespace models {
	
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
	    userAgent?: string;
	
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
	        this.userAgent = source["userAgent"];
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

