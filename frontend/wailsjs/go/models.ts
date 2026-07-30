export namespace core {
	
	export class AuditLog {
	    id: string;
	    timestamp: number;
	    type: string;
	    action: string;
	    target: string;
	    status: string;
	    reason?: string;
	
	    static createFrom(source: any = {}) {
	        return new AuditLog(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.timestamp = source["timestamp"];
	        this.type = source["type"];
	        this.action = source["action"];
	        this.target = source["target"];
	        this.status = source["status"];
	        this.reason = source["reason"];
	    }
	}
	export class CSVImportResult {
	    total: number;
	    imported: number;
	    skipped: number;
	    errors: string[];
	
	    static createFrom(source: any = {}) {
	        return new CSVImportResult(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.total = source["total"];
	        this.imported = source["imported"];
	        this.skipped = source["skipped"];
	        this.errors = source["errors"];
	    }
	}
	export class PasskeyData {
	    credentialId: string;
	    privateKey: string;
	    rpId: string;
	    userHandle?: string;
	    userName?: string;
	
	    static createFrom(source: any = {}) {
	        return new PasskeyData(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.credentialId = source["credentialId"];
	        this.privateKey = source["privateKey"];
	        this.rpId = source["rpId"];
	        this.userHandle = source["userHandle"];
	        this.userName = source["userName"];
	    }
	}
	export class PasswordHistory {
	    password: string;
	    timestamp: number;
	
	    static createFrom(source: any = {}) {
	        return new PasswordHistory(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.password = source["password"];
	        this.timestamp = source["timestamp"];
	    }
	}
	export class PasswordItem {
	    id: string;
	    type?: string;
	    title: string;
	    username: string;
	    password: string;
	    url?: string;
	    notes?: string;
	    isFavorite: boolean;
	    totpSecret?: string;
	    tags?: string[];
	    history?: PasswordHistory[];
	    updatedAt?: number;
	    passkey?: PasskeyData;
	
	    static createFrom(source: any = {}) {
	        return new PasswordItem(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.type = source["type"];
	        this.title = source["title"];
	        this.username = source["username"];
	        this.password = source["password"];
	        this.url = source["url"];
	        this.notes = source["notes"];
	        this.isFavorite = source["isFavorite"];
	        this.totpSecret = source["totpSecret"];
	        this.tags = source["tags"];
	        this.history = this.convertValues(source["history"], PasswordHistory);
	        this.updatedAt = source["updatedAt"];
	        this.passkey = this.convertValues(source["passkey"], PasskeyData);
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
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
	export class RemoteFileInfo {
	    size: number;
	    lastModified: string;
	    webUrl: string;
	
	    static createFrom(source: any = {}) {
	        return new RemoteFileInfo(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.size = source["size"];
	        this.lastModified = source["lastModified"];
	        this.webUrl = source["webUrl"];
	    }
	}

}

export namespace main {
	
	export class VaultInfo {
	    path: string;
	    sizeBytes: number;
	    sizeHuman: string;
	    exists: boolean;
	
	    static createFrom(source: any = {}) {
	        return new VaultInfo(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.path = source["path"];
	        this.sizeBytes = source["sizeBytes"];
	        this.sizeHuman = source["sizeHuman"];
	        this.exists = source["exists"];
	    }
	}

}

