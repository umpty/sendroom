// node_modules/@noble/hashes/utils.js
function isBytes$1(a) {
	return a instanceof Uint8Array || ArrayBuffer.isView(a) && a.constructor.name === "Uint8Array" && "BYTES_PER_ELEMENT" in a && a.BYTES_PER_ELEMENT === 1;
}
var atitle = (title) => title ? `"${title}" ` : "";
var hasOwn = (o, k) => Object.prototype.hasOwnProperty.call(o, k);
function anumber$1(n, title = "") {
	if (typeof n !== "number") throw new TypeError(atitle(title) + "expected number, got " + typeof n);
	if (!Number.isSafeInteger(n) || n < 0) throw new RangeError(atitle(title) + "expected integer >= 0, got " + n);
	return n;
}
function _checkOutputLength(length, title = "outputLen") {
	anumber$1(length, title);
	if (length >= 2 ** 29) throw new RangeError(atitle(title) + "expected fewer than 2^29 bytes");
	return length;
}
function abool(value, title = "") {
	if (typeof value !== "boolean") throw new TypeError(atitle(title) + "expected boolean, got type=" + typeof value);
	return value;
}
function abytes$1(value, length, title = "") {
	if (isBytes$1(value) && (length === void 0 || value.length === length)) return value;
	if (length !== void 0) anumber$1(length, "length");
	const bytes = isBytes$1(value);
	const ofLen = length !== void 0 ? ` of length ${length}` : "";
	const got = bytes ? `length=${value.length}` : `type=${typeof value}`;
	const message = atitle(title) + "expected Uint8Array" + ofLen + ", got " + got;
	if (!bytes) throw new TypeError(message);
	throw new RangeError(message);
}
function copyBytes(bytes) {
	return Uint8Array.from(abytes$1(bytes));
}
function ahash(h) {
	if (typeof h !== "function" || typeof h.create !== "function") throw new TypeError("expected hash wrapped by utils.createHasher");
	if (Object.prototype.hasOwnProperty.call(h, "tupleMode") && h.tupleMode) throw new TypeError("expected a byte-stream hash");
	anumber$1(h.outputLen);
	anumber$1(h.blockLen);
	if (h.outputLen < 1 || h.blockLen < 1) throw new Error("hash blockLen / outputLen must be >= 1");
}
var aobject = (value, label) => {
	if (value === null || typeof value !== "object" || Array.isArray(value) || Object.prototype.toString.call(value) !== "[object Object]") throw new TypeError(atitle(label === "object" ? "" : label) + "expected object, got type=" + typeof value);
};
var aopts = (value, label) => {
	aobject(value, label);
	if (ArrayBuffer.isView(value)) throw new TypeError(`"${label}" expected object, got ArrayBuffer view`);
	if (hasOwn(value, "__proto__")) throw new TypeError(`"${label}.__proto__" is not allowed`);
};
function aexists(instance, checkFinished = true) {
	if (checkFinished !== true && checkFinished !== false) throw new TypeError("\"checkFinished\" expected boolean, got type=" + typeof checkFinished);
	if (instance.destroyed) throw new Error("hash was destroyed");
	if (checkFinished && instance.finished) throw new Error("digest() was already called");
}
function aoutput(out, instance) {
	abytes$1(out, void 0, "output");
	const min = instance.outputLen;
	if (!(out.length >= min)) throw new RangeError("\"output\" expected length >= " + min);
}
function _i32(arr) {
	return new Int32Array(arr.buffer, arr.byteOffset, Math.floor(arr.byteLength / 4));
}
function clean(...arrays) {
	for (let i = 0; i < arrays.length; i++) arrays[i].fill(0);
}
function createView(arr) {
	return new DataView(arr.buffer, arr.byteOffset, arr.byteLength);
}
function byteSwap(word) {
	return word << 24 & 0xff000000 | word << 8 & 0xff0000 | word >>> 8 & 65280 | word >>> 24 & 255;
}
function byteSwap32(arr) {
	for (let i = 0; i < arr.length; i++) arr[i] = byteSwap(arr[i]);
	return arr;
}
var swap32IfBE = (() => new Uint8Array(new Uint32Array([287454020]).buffer)[0] === 68)() ? (u) => u : byteSwap32;
var hasHexBuiltin = (() => typeof Uint8Array.from([]).toHex === "function" && typeof Uint8Array.fromHex === "function")();
var hexes = Array.from({ length: 256 }, (_, i) => i.toString(16).padStart(2, "0"));
function bytesToHex(bytes) {
	abytes$1(bytes);
	if (hasHexBuiltin) return bytes.toHex();
	const batch = [];
	let hex = "";
	for (const byte of bytes) {
		batch.push(hexes[byte]);
		if (batch.length === 4096) {
			hex += batch.join("");
			batch.length = 0;
		}
	}
	return hex + batch.join("");
}
function asciiToBase16(ch) {
	return ch >= 48 && ch <= 57 ? ch - 48 : ch >= 65 && ch <= 70 ? ch - 55 : ch >= 97 && ch <= 102 ? ch - 87 : void 0;
}
function hexToBytes(hex) {
	if (typeof hex !== "string") throw new TypeError("hex string expected, got " + typeof hex);
	if (hasHexBuiltin) try {
		return Uint8Array.fromHex(hex);
	} catch (error) {
		if (error instanceof SyntaxError) throw new RangeError(error.message);
		throw error;
	}
	const hl = hex.length;
	const al = hl / 2;
	if (hl % 2) throw new RangeError("hex string expected, got unpadded hex of length " + hl);
	const array = new Uint8Array(al);
	for (let ai = 0, hi = 0; ai < al; ai++, hi += 2) {
		const n1 = asciiToBase16(hex.charCodeAt(hi));
		const n2 = asciiToBase16(hex.charCodeAt(hi + 1));
		if (n1 === void 0 || n2 === void 0) {
			const char = hex[hi] + hex[hi + 1];
			throw new RangeError("hex string expected, got non-hex character \"" + char + "\" at index " + hi);
		}
		array[ai] = n1 * 16 + n2;
	}
	return array;
}
function nextTick(onReject) {
	const host = globalThis;
	if (typeof host.scheduler?.yield === "function") {
		const promise = host.scheduler.yield();
		if (onReject) promise.catch(onReject);
		return promise;
	}
	return new Promise((resolve) => host.setTimeout(resolve, 0));
}
async function asyncLoop(iters, tick, cb, onReject) {
	anumber$1(iters, "iters");
	anumber$1(tick, "tick");
	if (typeof cb !== "function") throw new TypeError("callback must be a function");
	let ts = Date.now();
	for (let i = 0; i < iters; i++) {
		cb(i);
		const diff = Date.now() - ts;
		if (diff >= 0 && diff < tick) continue;
		await nextTick(onReject);
		ts = Date.now();
	}
}
function utf8ToBytes(str) {
	if (typeof str !== "string") throw new TypeError("string expected");
	const encoded = new TextEncoder().encode(str);
	try {
		return new Uint8Array(encoded);
	} finally {
		clean(encoded);
	}
}
function kdfInputToBytes(data, errorTitle = "") {
	if (typeof data === "string") return utf8ToBytes(data);
	return abytes$1(data, void 0, errorTitle);
}
function concatBytes(...arrays) {
	let sum = 0;
	for (let i = 0; i < arrays.length; i++) {
		const a = arrays[i];
		abytes$1(a);
		sum += a.length;
	}
	const res = new Uint8Array(sum);
	for (let i = 0, pad = 0; i < arrays.length; i++) {
		const a = arrays[i];
		res.set(a, pad);
		pad += a.length;
	}
	return res;
}
function checkOpts(defaults, opts, title = "opts", keys = []) {
	aopts(defaults, "defaults");
	if (opts !== void 0) aopts(opts, title);
	const merged = Object.assign(Object.create(null), defaults, opts);
	if (opts === void 0) return merged;
	const proto = Object.getPrototypeOf(opts);
	if ((proto === Object.prototype || proto === null) && Object.getOwnPropertyNames(opts).length === Object.keys(opts).length) return merged;
	for (const k of keys.concat(Object.keys(defaults))) if (hasOwn(opts, k)) {
		if (!Object.prototype.propertyIsEnumerable.call(opts, k)) merged[k] = opts[k];
	} else if (k in opts) for (let p = proto; p !== null; p = Object.getPrototypeOf(p)) {
		if (!hasOwn(p, k)) continue;
		if (p === Object.prototype) break;
		throw new TypeError(`"${k}" option must be an own property`);
	}
	return merged;
}
function _hashOnce(hash, message) {
	try {
		_checkOutputLength(hash.outputLen);
		return hash.update(message).digest();
	} catch (error) {
		hash.destroy();
		throw error;
	}
}
function _digestOutput(hash) {
	let out;
	try {
		out = new Uint8Array(_checkOutputLength(hash.outputLen));
		hash.digestInto(out);
		return out;
	} catch (error) {
		if (out) clean(out);
		hash.destroy();
		throw error;
	}
}
function _wrapShortHash(stateful, maxLen, direct, onlyDefaultOpts = false) {
	const U8_PROTOTYPE = Uint8Array.prototype;
	const GET_PROTOTYPE = Object.getPrototypeOf;
	const IS_VIEW = ArrayBuffer.isView;
	const HAS_OWN = Object.prototype.hasOwnProperty;
	const GET_TAG = Object.getOwnPropertyDescriptor(GET_PROTOTYPE(U8_PROTOTYPE), Symbol.toStringTag).get;
	const oneShot = (msg, opts) => onlyDefaultOpts && opts !== void 0 || !IS_VIEW(msg) || GET_PROTOTYPE(msg) !== U8_PROTOTYPE || GET_TAG.call(msg) !== "Uint8Array" || HAS_OWN.call(msg, "length") || HAS_OWN.call(msg, "buffer") || HAS_OWN.call(msg, "byteOffset") || HAS_OWN.call(msg, "byteLength") || msg.length > maxLen ? stateful(msg, opts) : direct(msg, msg.length);
	return Object.freeze(Object.assign(oneShot, stateful));
}
function _initHasher(hashC, hashCons, info) {
	const tmp = hashCons(void 0);
	hashC.outputLen = tmp.outputLen;
	hashC.blockLen = tmp.blockLen;
	hashC.canXOF = tmp.canXOF;
	hashC.create = (opts) => hashCons(opts);
	if (info) Object.assign(hashC, info);
	return Object.freeze(hashC);
}
function _createHasher(hashCons, info) {
	const hashC = (msg, opts) => {
		const h = hashCons(opts);
		try {
			return h.update(msg).digest();
		} catch (error) {
			h.destroy();
			throw error;
		}
	};
	return _initHasher(hashC, hashCons, info);
}
function randomBytes(bytesLength = 32) {
	anumber$1(bytesLength, "bytesLength");
	const cr = typeof globalThis === "object" ? globalThis.crypto : null;
	if (typeof cr?.getRandomValues !== "function") throw new Error("crypto.getRandomValues must be defined");
	if (bytesLength > 65536) throw new RangeError(`"bytesLength" expected <= 65536, got ${bytesLength}`);
	return cr.getRandomValues(new Uint8Array(bytesLength));
}
var oidNist = (suffix) => ({ oid: Uint8Array.from([
	6,
	9,
	96,
	134,
	72,
	1,
	101,
	3,
	4,
	2,
	suffix
]) });
// node_modules/@noble/hashes/hmac.js
var _HMAC = class {
	oHash;
	iHash;
	blockLen;
	outputLen;
	canXOF = false;
	finished = false;
	destroyed = false;
	constructor(hash, key) {
		ahash(hash);
		abytes$1(key, void 0, "key");
		this.iHash = hash.create();
		if (typeof this.iHash.update !== "function") throw new Error("expected Hash instance");
		this.blockLen = this.iHash.blockLen;
		this.outputLen = this.iHash.outputLen;
		const blockLen = this.blockLen;
		const pad = new Uint8Array(blockLen);
		let hashedKey;
		let oHash;
		try {
			if (key.length > blockLen) {
				const keyHash = hash.create();
				try {
					hashedKey = new Uint8Array(_checkOutputLength(keyHash.outputLen));
					keyHash.update(key).digestInto(hashedKey);
				} finally {
					keyHash.destroy();
				}
			}
			pad.set(hashedKey ?? key);
			for (let i = 0; i < pad.length; i++) pad[i] ^= 54;
			this.iHash.update(pad);
			this.oHash = oHash = hash.create();
			for (let i = 0; i < pad.length; i++) pad[i] ^= 106;
			oHash.update(pad);
		} catch (error) {
			this.iHash.destroy();
			oHash?.destroy();
			throw error;
		} finally {
			clean(pad);
			if (hashedKey) clean(hashedKey);
		}
	}
	update(buf) {
		aexists(this);
		this.iHash.update(buf);
		return this;
	}
	digestInto(out) {
		aexists(this);
		aoutput(out, this);
		this.finished = true;
		const buf = out.subarray(0, this.outputLen);
		this.iHash.digestInto(buf);
		this.oHash.update(buf);
		this.oHash.digestInto(buf);
		this.destroy();
	}
	digest() {
		aexists(this);
		return _digestOutput(this);
	}
	_cloneInto(to) {
		const existing = to;
		to ||= Object.create(Object.getPrototypeOf(this), {});
		const { oHash, iHash, finished, destroyed, blockLen, outputLen, canXOF } = this;
		to = to;
		to.finished = finished;
		to.destroyed = destroyed;
		to.blockLen = blockLen;
		to.outputLen = outputLen;
		to.canXOF = canXOF;
		to.oHash = oHash._cloneInto(existing?.oHash);
		to.iHash = iHash._cloneInto(existing?.iHash);
		return to;
	}
	clone() {
		return this._cloneInto();
	}
	destroy() {
		this.destroyed = true;
		this.oHash.destroy();
		this.iHash.destroy();
	}
};
var hmac = (() => {
	const hmac_ = ((hash, key, message) => _hashOnce(new _HMAC(hash, key), message));
	hmac_.create = (hash, key) => new _HMAC(hash, key);
	return hmac_;
})();
// node_modules/@noble/hashes/hkdf.js
function extract(hash, ikm, salt) {
	ahash(hash);
	if (salt === void 0) salt = new Uint8Array(hash.outputLen);
	return hmac(hash, salt, ikm);
}
var HKDF_COUNTER = Uint8Array.of(0);
var EMPTY_BUFFER = Uint8Array.of();
function expand(hash, prk, info, length = 32, _recycled) {
	ahash(hash);
	anumber$1(length, "length");
	abytes$1(prk, void 0, "prk");
	const olen = hash.outputLen;
	if (prk.length < olen) throw new Error("\"prk\" must be at least HashLen octets");
	if (length > 255 * olen) throw new Error("Length must be <= 255*HashLen");
	const blocks = Math.ceil(length / olen);
	if (info === void 0) info = EMPTY_BUFFER;
	else abytes$1(info, void 0, "info");
	if (!blocks) {
		if (_recycled) clean(prk);
		return new Uint8Array();
	}
	const okm = _recycled && blocks === 1 ? prk : new Uint8Array(blocks * olen);
	const { iHash, oHash } = hmac.create(hash, prk);
	const T = _recycled ? prk : new Uint8Array(olen);
	const worker = blocks > 1 ? _recycled?.iHash || hash.create() : void 0;
	for (let counter = 0; counter < blocks - 1; counter++) {
		HKDF_COUNTER[0] = counter + 1;
		const iWork = iHash._cloneInto(worker);
		if (counter) iWork.update(T);
		iWork.update(info).update(HKDF_COUNTER).digestInto(T);
		oHash._cloneInto(worker).update(T).digestInto(T);
		okm.set(T, olen * counter);
	}
	HKDF_COUNTER[0] = blocks;
	if (blocks > 1) iHash.update(T);
	iHash.update(info).update(HKDF_COUNTER).digestInto(T);
	oHash.update(T).digestInto(T);
	okm.set(T, olen * (blocks - 1));
	iHash.destroy();
	oHash.destroy();
	worker?.destroy();
	if (T !== okm) clean(T);
	clean(HKDF_COUNTER);
	if (length === okm.length) return okm;
	const res = okm.slice(0, length);
	clean(okm);
	return res;
}
var hkdf = (hash, ikm, salt, info, length) => {
	ahash(hash);
	anumber$1(length, "length");
	if (salt === void 0) salt = new Uint8Array(hash.outputLen);
	const HMAC = hmac.create(hash, salt).update(ikm);
	return expand(hash, HMAC.digest(), info, length, HMAC);
};
// node_modules/@noble/hashes/_u64.js
var fromNumH = (n) => n / 2 ** 32 | 0;
var fromNumL = (n) => n >>> 0;
function setU64FromNum(view, byteOffset, n, isLE) {
	const h = fromNumH(n);
	const l = fromNumL(n);
	view.setUint32(byteOffset, isLE ? l : h, isLE);
	view.setUint32(byteOffset + 4, isLE ? h : l, isLE);
}
// node_modules/@noble/hashes/_md.js
var HashMD = class {
	blockLen;
	outputLen;
	canXOF = false;
	padOffset;
	isLE;
	buffer;
	view;
	finished = false;
	length = 0;
	pos = 0;
	destroyed = false;
	constructor(blockLen, outputLen, padOffset, isLE) {
		anumber$1(blockLen, "blockLen");
		anumber$1(outputLen, "outputLen");
		anumber$1(padOffset, "padOffset");
		abool(isLE, "isLE");
		this.blockLen = blockLen;
		this.outputLen = outputLen;
		this.padOffset = padOffset;
		this.isLE = isLE;
		this.buffer = new Uint8Array(blockLen);
		this.view = createView(this.buffer);
	}
	update(data) {
		aexists(this);
		abytes$1(data);
		const { view, buffer, blockLen } = this;
		const len = data.length;
		let processed = false;
		for (let pos = 0; pos < len;) {
			const take = Math.min(blockLen - this.pos, len - pos);
			if (take === blockLen) {
				if (len - pos < 2 * blockLen && data.byteLength - pos >= blockLen) {
					buffer.set(len === blockLen ? data : data.subarray(pos, pos + blockLen));
					this.process(view, 0);
					buffer.fill(0);
					pos += blockLen;
					processed = true;
					continue;
				}
				const dataView = createView(data);
				for (; blockLen <= len - pos; pos += blockLen) this.process(dataView, pos);
				processed = true;
				continue;
			}
			buffer.set(pos === 0 && take === len ? data : data.subarray(pos, pos + take), this.pos);
			this.pos += take;
			pos += take;
			if (this.pos === blockLen) {
				this.process(view, 0);
				this.pos = 0;
				processed = true;
			}
		}
		this.length += data.length;
		if (processed) this.roundClean();
		return this;
	}
	digestInto(out) {
		aexists(this);
		aoutput(out, this);
		this.finished = true;
		const { buffer, view, blockLen, isLE } = this;
		let { pos } = this;
		buffer[pos++] = 128;
		buffer.fill(0, pos);
		if (this.padOffset > blockLen - pos) {
			this.process(view, 0);
			buffer.fill(0);
		}
		setU64FromNum(view, blockLen - 8, this.length * 8, isLE);
		this.process(view, 0);
		this.roundClean();
		const len = this.outputLen;
		const outLen = len / 4;
		const state = this.get();
		if (len % 4 || outLen > state.length) throw new Error("invalid outputLen");
		for (let i = 0, p = 0; i < outLen; i++, p += 4) {
			const w = state[i];
			if (isLE) {
				out[p] = w;
				out[p + 1] = w >>> 8;
				out[p + 2] = w >>> 16;
				out[p + 3] = w >>> 24;
			} else {
				out[p] = w >>> 24;
				out[p + 1] = w >>> 16;
				out[p + 2] = w >>> 8;
				out[p + 3] = w;
			}
		}
	}
	digest() {
		const { buffer, outputLen } = this;
		this.digestInto(buffer);
		const res = buffer.slice(0, outputLen);
		this.destroy();
		return res;
	}
	_cloneIntoMeta(to) {
		const { buffer, length, finished, destroyed, pos } = this;
		to.destroyed = destroyed;
		to.finished = finished;
		to.length = length;
		to.pos = pos;
		if (pos) to.buffer.set(buffer);
		return to;
	}
	clone() {
		return this._cloneInto();
	}
};
function _primeRoots(out, fn, check) {
	let h = 0;
	for (let p = 2, i = 0; i < out.length; p++) {
		let d = 2;
		while (p % d) d++;
		if (d === p) {
			const w = fn(p) % 1 * 2 ** 32 | 0;
			out[i++] = w;
			h = (h << 5) - h + w | 0;
		}
	}
	if (h !== check) throw new Error("invalid SHA2 constants");
	return out;
}
var SHA256_IV = _primeRoots(new Uint32Array(8), Math.sqrt, -0x5a65adff);
// node_modules/@noble/hashes/sha2.js
var SHA256_K = _primeRoots(new Int32Array(64), Math.cbrt, -366505483);
var SHA256_W = new Int32Array(new ArrayBuffer(64));
var sha256OneShotBusy = false;
function setBig32(out, pos, word) {
	out[pos] = word >>> 24;
	out[pos + 1] = word >>> 16;
	out[pos + 2] = word >>> 8;
	out[pos + 3] = word;
}
var SHA256_S = new Int32Array(8);
function sha256Compress(S, W) {
	let A = S[0], B = S[1], C = S[2], D = S[3], E = S[4], F = S[5], G = S[6], H = S[7];
	let T1 = 0, T2 = 0;
	for (let i = 0; i < 64; i += 2) {
		const j = i & 15;
		let w0 = W[j];
		if (i >= 16) {
			const W15 = W[j + 1 & 15], W2 = W[j + 14 & 15];
			w0 = (w0 + ((W15 >>> 7 | W15 << 25) ^ (W15 >>> 18 | W15 << 14) ^ W15 >>> 3) | 0) + (W[j + 9 & 15] + ((W2 >>> 17 | W2 << 15) ^ (W2 >>> 19 | W2 << 13) ^ W2 >>> 10) | 0) | 0;
			W[j] = w0;
		}
		T1 = ((H + SHA256_K[i] | 0) + w0 | 0) + (G ^ E & (F ^ G)) | 0;
		T1 = T1 + ((E >>> 6 | E << 26) ^ (E >>> 11 | E << 21) ^ (E >>> 25 | E << 7)) | 0;
		T2 = ((A >>> 2 | A << 30) ^ (A >>> 13 | A << 19) ^ (A >>> 22 | A << 10)) + (A & B ^ C & (A ^ B)) | 0;
		H = G;
		G = F;
		F = E;
		E = D + T1 | 0;
		D = C;
		C = B;
		B = A;
		A = T1 + T2 | 0;
		const j1 = i + 1 & 15;
		let w1 = W[j1];
		if (i >= 16) {
			const W15 = W[j1 + 1 & 15], W2 = W[j1 + 14 & 15];
			w1 = (w1 + ((W15 >>> 7 | W15 << 25) ^ (W15 >>> 18 | W15 << 14) ^ W15 >>> 3) | 0) + (W[j1 + 9 & 15] + ((W2 >>> 17 | W2 << 15) ^ (W2 >>> 19 | W2 << 13) ^ W2 >>> 10) | 0) | 0;
			W[j1] = w1;
		}
		T1 = ((H + SHA256_K[i + 1] | 0) + w1 | 0) + (G ^ E & (F ^ G)) | 0;
		T1 = T1 + ((E >>> 6 | E << 26) ^ (E >>> 11 | E << 21) ^ (E >>> 25 | E << 7)) | 0;
		T2 = ((A >>> 2 | A << 30) ^ (A >>> 13 | A << 19) ^ (A >>> 22 | A << 10)) + (A & B ^ C & (A ^ B)) | 0;
		H = G;
		G = F;
		F = E;
		E = D + T1 | 0;
		D = C;
		C = B;
		B = A;
		A = T1 + T2 | 0;
	}
	S[0] = A + S[0] | 0;
	S[1] = B + S[1] | 0;
	S[2] = C + S[2] | 0;
	S[3] = D + S[3] | 0;
	S[4] = E + S[4] | 0;
	S[5] = F + S[5] | 0;
	S[6] = G + S[6] | 0;
	S[7] = H + S[7] | 0;
}
function sha256OneShotCore(input, len, IV, outputLen, W, S) {
	S.set(IV);
	for (let start = 0;; start += 64) {
		const blockLen = Math.min(64, Math.max(0, len - start));
		let pos = 0;
		for (; pos + 4 <= blockLen; pos += 4) {
			const offset = start + pos;
			W[pos >>> 2] = input[offset] << 24 | input[offset + 1] << 16 | input[offset + 2] << 8 | input[offset + 3];
		}
		for (let i = pos >>> 2; i < 16; i++) W[i] = 0;
		let word = 0;
		let shift = 24;
		for (; pos < blockLen; pos++, shift -= 8) word |= input[start + pos] << shift;
		if (len >= start && blockLen < 64) W[pos >>> 2] = word | 128 << shift;
		const last = len - start < 56;
		if (last) W[15] = len * 8;
		sha256Compress(S, W);
		if (last) break;
	}
	const out = new Uint8Array(outputLen);
	for (let pos = 0; pos < outputLen; pos += 4) setBig32(out, pos, S[pos >>> 2]);
	return out;
}
function sha256HashOneShot(input, len, IV, outputLen) {
	const shared = !sha256OneShotBusy;
	const W = shared ? SHA256_W : new Int32Array(16);
	const S = shared ? SHA256_S : new Int32Array(8);
	if (shared) sha256OneShotBusy = true;
	try {
		return sha256OneShotCore(input, len, IV, outputLen, W, S);
	} finally {
		for (let i = 0; i < 16; i++) W[i] = 0;
		for (let i = 0; i < 8; i++) S[i] = 0;
		if (shared) sha256OneShotBusy = false;
	}
}
function sha256Wrap(stateful, IV) {
	const outputLen = stateful.outputLen;
	return _wrapShortHash(stateful, 119, (input, len) => sha256HashOneShot(input, len, IV, outputLen));
}
var SHA2_32B = class extends HashMD {
	S;
	constructor(outputLen, IV) {
		super(64, outputLen, 8, false);
		const S = new Int32Array(8);
		S.set(IV);
		this.S = S;
	}
	get() {
		return this.S;
	}
	_cloneInto(to) {
		(to ||= new this.constructor()).S.set(this.S);
		return this._cloneIntoMeta(to);
	}
	process(view, offset) {
		for (let i = 0; i < 16; i++, offset += 4) SHA256_W[i] = view.getInt32(offset, false);
		sha256Compress(this.S, SHA256_W);
	}
	roundClean() {
		for (let i = 0; i < 16; i++) SHA256_W[i] = 0;
	}
	destroy() {
		this.destroyed = true;
		this.buffer.fill(0);
		for (let i = 0; i < 8; i++) this.S[i] = 0;
	}
};
var _SHA256 = class extends SHA2_32B {
	constructor() {
		super(32, SHA256_IV);
	}
};
var sha256 = sha256Wrap(_createHasher(() => new _SHA256(), oidNist(1)), SHA256_IV);
// node_modules/@noble/hashes/scrypt.js
var swapWordsIfBE = swap32IfBE;
var scryptSha256 = _createHasher(() => new _SHA256());
function scryptPbkdf2(password, salt, dkLen, out) {
	const p = kdfInputToBytes(password, "password");
	try {
		const s = kdfInputToBytes(salt, "salt");
		try {
			const DK = out ?? new Uint8Array(dkLen);
			const { iHash, oHash, outputLen } = hmac.create(scryptSha256, p);
			const u = new Uint8Array(outputLen);
			const counter = new Uint8Array(4);
			const view = createView(counter);
			const salted = iHash._cloneInto().update(s);
			const work = oHash._cloneInto();
			iHash._cloneInto;
			oHash._cloneInto;
			for (let ti = 1, pos = 0; pos < dkLen; ti++, pos += outputLen) {
				const Ti = DK.subarray(pos, pos + outputLen);
				view.setInt32(0, ti, false);
				salted._cloneInto(work).update(counter).digestInto(u);
				oHash._cloneInto(work).update(u).digestInto(u);
				Ti.set(u.subarray(0, Ti.length));
			}
			iHash.destroy();
			oHash.destroy();
			salted.destroy();
			work.destroy();
			clean(u);
			return DK;
		} finally {
			if (typeof salt === "string") clean(s);
		}
	} finally {
		if (typeof password === "string") clean(p);
	}
}
var SCRYPT_DEFAULT_MAXMEM = 0x40000800;
function BlockMix(input, ii, out, oi, r) {
	let head = oi;
	let tail = oi + 16 * r;
	const si = ii + (2 * r - 1) * 16;
	let s00 = input[si], s01 = input[si + 1];
	let s02 = input[si + 2], s03 = input[si + 3];
	let s04 = input[si + 4], s05 = input[si + 5];
	let s06 = input[si + 6], s07 = input[si + 7];
	let s08 = input[si + 8], s09 = input[si + 9];
	let s10 = input[si + 10], s11 = input[si + 11];
	let s12 = input[si + 12], s13 = input[si + 13];
	let s14 = input[si + 14], s15 = input[si + 15];
	for (let block = 0; block < 2 * r; block++) {
		s00 ^= input[ii];
		s01 ^= input[ii + 1];
		s02 ^= input[ii + 2];
		s03 ^= input[ii + 3];
		s04 ^= input[ii + 4];
		s05 ^= input[ii + 5];
		s06 ^= input[ii + 6];
		s07 ^= input[ii + 7];
		s08 ^= input[ii + 8];
		s09 ^= input[ii + 9];
		s10 ^= input[ii + 10];
		s11 ^= input[ii + 11];
		s12 ^= input[ii + 12];
		s13 ^= input[ii + 13];
		s14 ^= input[ii + 14];
		s15 ^= input[ii + 15];
		ii += 16;
		let x00 = s00, x01 = s01, x02 = s02, x03 = s03, x04 = s04, x05 = s05, x06 = s06, x07 = s07, x08 = s08, x09 = s09, x10 = s10, x11 = s11, x12 = s12, x13 = s13, x14 = s14, x15 = s15;
		for (let round = 0; round < 4; round++) {
			{
				const t = x00 + x12 | 0;
				x04 ^= t << 7 | t >>> 25;
			}
			{
				const t = x04 + x00 | 0;
				x08 ^= t << 9 | t >>> 23;
			}
			{
				const t = x08 + x04 | 0;
				x12 ^= t << 13 | t >>> 19;
			}
			{
				const t = x12 + x08 | 0;
				x00 ^= t << 18 | t >>> 14;
			}
			{
				const t = x05 + x01 | 0;
				x09 ^= t << 7 | t >>> 25;
			}
			{
				const t = x09 + x05 | 0;
				x13 ^= t << 9 | t >>> 23;
			}
			{
				const t = x13 + x09 | 0;
				x01 ^= t << 13 | t >>> 19;
			}
			{
				const t = x01 + x13 | 0;
				x05 ^= t << 18 | t >>> 14;
			}
			{
				const t = x10 + x06 | 0;
				x14 ^= t << 7 | t >>> 25;
			}
			{
				const t = x14 + x10 | 0;
				x02 ^= t << 9 | t >>> 23;
			}
			{
				const t = x02 + x14 | 0;
				x06 ^= t << 13 | t >>> 19;
			}
			{
				const t = x06 + x02 | 0;
				x10 ^= t << 18 | t >>> 14;
			}
			{
				const t = x15 + x11 | 0;
				x03 ^= t << 7 | t >>> 25;
			}
			{
				const t = x03 + x15 | 0;
				x07 ^= t << 9 | t >>> 23;
			}
			{
				const t = x07 + x03 | 0;
				x11 ^= t << 13 | t >>> 19;
			}
			{
				const t = x11 + x07 | 0;
				x15 ^= t << 18 | t >>> 14;
			}
			{
				const t = x00 + x03 | 0;
				x01 ^= t << 7 | t >>> 25;
			}
			{
				const t = x01 + x00 | 0;
				x02 ^= t << 9 | t >>> 23;
			}
			{
				const t = x02 + x01 | 0;
				x03 ^= t << 13 | t >>> 19;
			}
			{
				const t = x03 + x02 | 0;
				x00 ^= t << 18 | t >>> 14;
			}
			{
				const t = x05 + x04 | 0;
				x06 ^= t << 7 | t >>> 25;
			}
			{
				const t = x06 + x05 | 0;
				x07 ^= t << 9 | t >>> 23;
			}
			{
				const t = x07 + x06 | 0;
				x04 ^= t << 13 | t >>> 19;
			}
			{
				const t = x04 + x07 | 0;
				x05 ^= t << 18 | t >>> 14;
			}
			{
				const t = x10 + x09 | 0;
				x11 ^= t << 7 | t >>> 25;
			}
			{
				const t = x11 + x10 | 0;
				x08 ^= t << 9 | t >>> 23;
			}
			{
				const t = x08 + x11 | 0;
				x09 ^= t << 13 | t >>> 19;
			}
			{
				const t = x09 + x08 | 0;
				x10 ^= t << 18 | t >>> 14;
			}
			{
				const t = x15 + x14 | 0;
				x12 ^= t << 7 | t >>> 25;
			}
			{
				const t = x12 + x15 | 0;
				x13 ^= t << 9 | t >>> 23;
			}
			{
				const t = x13 + x12 | 0;
				x14 ^= t << 13 | t >>> 19;
			}
			{
				const t = x14 + x13 | 0;
				x15 ^= t << 18 | t >>> 14;
			}
		}
		const o = block & 1 ? tail : head;
		s00 = s00 + x00 | 0;
		out[o] = s00;
		s01 = s01 + x01 | 0;
		out[o + 1] = s01;
		s02 = s02 + x02 | 0;
		out[o + 2] = s02;
		s03 = s03 + x03 | 0;
		out[o + 3] = s03;
		s04 = s04 + x04 | 0;
		out[o + 4] = s04;
		s05 = s05 + x05 | 0;
		out[o + 5] = s05;
		s06 = s06 + x06 | 0;
		out[o + 6] = s06;
		s07 = s07 + x07 | 0;
		out[o + 7] = s07;
		s08 = s08 + x08 | 0;
		out[o + 8] = s08;
		s09 = s09 + x09 | 0;
		out[o + 9] = s09;
		s10 = s10 + x10 | 0;
		out[o + 10] = s10;
		s11 = s11 + x11 | 0;
		out[o + 11] = s11;
		s12 = s12 + x12 | 0;
		out[o + 12] = s12;
		s13 = s13 + x13 | 0;
		out[o + 13] = s13;
		s14 = s14 + x14 | 0;
		out[o + 14] = s14;
		s15 = s15 + x15 | 0;
		out[o + 15] = s15;
		if (block & 1) tail += 16;
		else head += 16;
	}
}
function scryptInit(password, salt, _opts) {
	const { N, r, p, dkLen, asyncTick, maxmem, onProgress } = checkOpts({
		dkLen: 32,
		asyncTick: 10,
		maxmem: SCRYPT_DEFAULT_MAXMEM
	}, _opts, "opts", [
		"N",
		"r",
		"p",
		"onProgress"
	]);
	anumber$1(N, "N");
	anumber$1(r, "r");
	anumber$1(p, "p");
	anumber$1(dkLen, "dkLen");
	anumber$1(asyncTick, "asyncTick");
	anumber$1(maxmem, "maxmem");
	if (onProgress !== void 0 && typeof onProgress !== "function") throw new TypeError("\"onProgress\" must be a function");
	if (r < 1) throw new Error("\"r\" expected integer >= 1");
	const blockSize = 128 * r;
	const blockSize32 = blockSize / 4;
	const pow32 = Math.pow(2, 32);
	if (N <= 1 || (N & N - 1) !== 0 || N > pow32) throw new Error("\"N\" expected a power of 2, and 2^1 <= N <= 2^32");
	if (p < 1 || p > (pow32 - 1) * 32 / blockSize) throw new Error("\"p\" expected integer 1..((2^32 - 1) * 32) / (128 * r)");
	if (dkLen < 1 || dkLen > (pow32 - 1) * 32) throw new RangeError("\"dkLen\" expected integer 1..(2^32 - 1) * 32");
	_checkOutputLength(dkLen, "dkLen");
	const memUsed = blockSize * (N + p + 1);
	if (memUsed > maxmem) throw new RangeError("\"maxmem\" limit was hit: memUsed(128*r*(N+p+1))=" + memUsed + ", maxmem=" + maxmem);
	if (dkLen > maxmem) throw new RangeError("\"maxmem\" limit was hit: dkLen=" + dkLen + ", maxmem=" + maxmem);
	const bytes = kdfInputToBytes(password, "password");
	if (typeof salt !== "string") abytes$1(salt, void 0, "salt");
	const pwd = typeof password === "string" ? bytes : copyBytes(bytes);
	let B;
	let V;
	let tmp;
	try {
		const workspace = new Uint8Array(blockSize * p);
		B = workspace;
		scryptPbkdf2(pwd, salt, workspace.length, workspace);
		V = new Int32Array(blockSize32 * N);
		tmp = new Int32Array(blockSize32);
	} catch (error) {
		clean(pwd);
		if (B) clean(B);
		throw error;
	}
	const B32 = _i32(B);
	let blockMixCb;
	if (onProgress) {
		const totalBlockMix = 2 * N * p;
		const callbackPer = Math.max(Math.floor(totalBlockMix / 1e4), 1);
		let blockMixCnt = 0;
		blockMixCb = () => {
			blockMixCnt++;
			if (onProgress && (!(blockMixCnt % callbackPer) || blockMixCnt === totalBlockMix)) try {
				onProgress(blockMixCnt / totalBlockMix);
			} catch (e) {
				clean(B, V, tmp, pwd);
				throw e;
			}
		};
	}
	return {
		N,
		r,
		p,
		dkLen,
		blockSize32,
		V,
		B32,
		B,
		tmp,
		pwd,
		blockMixCb,
		asyncTick
	};
}
function scryptOutput(pwd, dkLen, B, V, tmp) {
	try {
		return scryptPbkdf2(pwd, B, dkLen);
	} finally {
		clean(B, V, tmp, pwd);
	}
}
function scrypt(password, salt, opts) {
	const { N, r, p, dkLen, blockSize32, V, B32, B, tmp, pwd, blockMixCb } = scryptInit(password, salt, opts);
	swapWordsIfBE(B32);
	const mask = N - 1;
	for (let pi = 0; pi < p; pi++) {
		const Pi = blockSize32 * pi;
		for (let i = 0; i < blockSize32; i++) V[i] = B32[Pi + i];
		for (let i = 0, pos = 0; i < N - 1; i++) {
			BlockMix(V, pos, V, pos += blockSize32, r);
			if (blockMixCb) blockMixCb();
		}
		BlockMix(V, (N - 1) * blockSize32, B32, Pi, r);
		if (blockMixCb) blockMixCb();
		let cur = B32;
		let curOff = Pi;
		let next = tmp;
		let nextOff = 0;
		for (let i = 0; i < N; i++) {
			const vj = ((cur[curOff + blockSize32 - 16] & mask) >>> 0) * blockSize32;
			for (let k = 0; k < blockSize32; k += 8) {
				const cp = curOff + k;
				const vp = vj + k;
				cur[cp] ^= V[vp];
				cur[cp + 1] ^= V[vp + 1];
				cur[cp + 2] ^= V[vp + 2];
				cur[cp + 3] ^= V[vp + 3];
				cur[cp + 4] ^= V[vp + 4];
				cur[cp + 5] ^= V[vp + 5];
				cur[cp + 6] ^= V[vp + 6];
				cur[cp + 7] ^= V[vp + 7];
			}
			BlockMix(cur, curOff, next, nextOff, r);
			const ta = cur;
			cur = next;
			next = ta;
			const to = curOff;
			curOff = nextOff;
			nextOff = to;
			if (blockMixCb) blockMixCb();
		}
	}
	swapWordsIfBE(B32);
	return scryptOutput(pwd, dkLen, B, V, tmp);
}
async function scryptAsync(password, salt, opts) {
	const { N, r, p, dkLen, blockSize32, V, B32, B, tmp, pwd, blockMixCb, asyncTick } = scryptInit(password, salt, opts);
	const abort = () => clean(B, V, tmp, pwd);
	swapWordsIfBE(B32);
	const mask = N - 1;
	for (let pi = 0; pi < p; pi++) {
		const Pi = blockSize32 * pi;
		for (let i = 0; i < blockSize32; i++) V[i] = B32[Pi + i];
		let pos = 0;
		await asyncLoop(N - 1, asyncTick, () => {
			BlockMix(V, pos, V, pos += blockSize32, r);
			if (blockMixCb) blockMixCb();
		}, abort);
		BlockMix(V, (N - 1) * blockSize32, B32, Pi, r);
		if (blockMixCb) blockMixCb();
		let cur = B32;
		let curOff = Pi;
		let next = tmp;
		let nextOff = 0;
		await asyncLoop(N, asyncTick, () => {
			const vj = ((cur[curOff + blockSize32 - 16] & mask) >>> 0) * blockSize32;
			for (let k = 0; k < blockSize32; k += 8) {
				const cp = curOff + k;
				const vp = vj + k;
				cur[cp] ^= V[vp];
				cur[cp + 1] ^= V[vp + 1];
				cur[cp + 2] ^= V[vp + 2];
				cur[cp + 3] ^= V[vp + 3];
				cur[cp + 4] ^= V[vp + 4];
				cur[cp + 5] ^= V[vp + 5];
				cur[cp + 6] ^= V[vp + 6];
				cur[cp + 7] ^= V[vp + 7];
			}
			BlockMix(cur, curOff, next, nextOff, r);
			const ta = cur;
			cur = next;
			next = ta;
			const to = curOff;
			curOff = nextOff;
			nextOff = to;
			if (blockMixCb) blockMixCb();
		}, abort);
	}
	swapWordsIfBE(B32);
	return scryptOutput(pwd, dkLen, B, V, tmp);
}
// node_modules/@scure/base/index.js
var freeze = (fn) => Object.freeze(fn());
function isBytes(a) {
	return a instanceof Uint8Array || ArrayBuffer.isView(a) && a.constructor.name === "Uint8Array" && "BYTES_PER_ELEMENT" in a && a.BYTES_PER_ELEMENT === 1;
}
function abytes(b) {
	if (!isBytes(b)) throw new TypeError("Uint8Array expected");
}
function isArrayOf(isString, arr) {
	if (!Array.isArray(arr)) return false;
	if (arr.length === 0) return true;
	if (isString) return arr.every((item) => typeof item === "string");
	else return arr.every((item) => Number.isSafeInteger(item));
}
function afn(input) {
	if (typeof input !== "function") throw new TypeError("function expected");
	return true;
}
function astr(label, input) {
	if (typeof input !== "string") throw new TypeError(`${label}: string expected`);
	return true;
}
function anumber(n, title = "number") {
	if (typeof n !== "number") throw new TypeError(`${title}: expected number, got ${typeof n}`);
	if (!Number.isSafeInteger(n)) throw new RangeError(`${title}: expected safe integer, got ${n}`);
}
function anumArr(label, input) {
	if (!isArrayOf(false, input)) throw new TypeError(`${label}: array of numbers expected`);
}
function chain(...args) {
	const id = (a) => a;
	const wrap = (a, b) => (c) => a(b(c));
	return {
		encode: args.map((x) => x.encode).reduceRight(wrap, id),
		decode: args.map((x) => x.decode).reduce(wrap, id)
	};
}
function bytesChain(...args) {
	return chain(...args);
}
var powers = (() => {
	let res = [];
	for (let i = 0; i < 40; i++) res.push(2 ** i);
	return res;
})();
function u8ToNumArr(u8, len = u8.length) {
	const res = new Array(len);
	for (let i = 0; i < len; i++) res[i] = u8[i];
	return res;
}
var asciiDecoder = (() => {
	try {
		const decoder = new TextDecoder();
		return decoder.decode(Uint8Array.of(65, 48, 43, 127)) === "A0+" ? decoder : void 0;
	} catch (e) {
		return;
	}
})();
var B2S_CHUNK = 8192;
function charcodesToString(codes) {
	const len = codes.length;
	if (asciiDecoder !== void 0 && len >= 12) return asciiDecoder.decode(codes);
	if (len <= B2S_CHUNK) return String.fromCharCode.apply(null, codes);
	let res = "";
	for (let i = 0; i < len; i += B2S_CHUNK) res += String.fromCharCode.apply(null, codes.subarray(i, i + B2S_CHUNK));
	return res;
}
function radix2(bits) {
	anumber(bits);
	if (bits <= 0 || bits > 8) throw new RangeError("radix2: bits should be in (0..8]");
	const mask = powers[bits] - 1;
	return {
		encode: (bytes) => {
			abytes(bytes);
			const len = bytes.length;
			const res = new Uint8Array(Math.ceil(len * 8 / bits));
			let carry = 0;
			let pos = 0;
			let j = 0;
			for (let i = 0; i < len;) {
				if (i + 2 < len) {
					carry = carry << 24 | bytes[i] << 16 | bytes[i + 1] << 8 | bytes[i + 2];
					pos += 24;
					i += 3;
				} else {
					carry = (carry << 8 | bytes[i]) & 65535;
					pos += 8;
					i++;
				}
				for (;;) {
					pos -= bits;
					res[j++] = carry >> pos & mask;
					if (pos < bits) break;
				}
			}
			if (pos > 0) res[j] = carry << bits - pos & mask;
			return res;
		},
		decode: (digits) => {
			const len = digits.length;
			const res = new Uint8Array(Math.floor(len * bits / 8));
			let carry = 0;
			let pos = 0;
			let j = 0;
			for (let i = 0; i < len; i++) {
				carry = (carry << bits | digits[i]) & 65535;
				pos += bits;
				for (; pos >= 8; pos -= 8) res[j++] = carry >> pos - 8 & 255;
			}
			carry = carry << 8 - pos & 255;
			if (pos >= bits) throw new Error("Excess padding");
			if (carry > 0) throw new Error(`Non-zero padding: ${carry}`);
			return res;
		}
	};
}
function alphabet(letters, aliases) {
	const len = letters.length;
	if (len > 128) throw new Error("alphabet: max 128 letters");
	const encTable = new Uint8Array(len);
	const decTable = new Int8Array(128).fill(-1);
	for (let i = 0; i < len; i++) {
		const code = letters.charCodeAt(i);
		if (letters.codePointAt(i) !== code || code > 127) throw new Error("alphabet: single-char ASCII letters only");
		encTable[i] = code;
		decTable[code] = i;
	}
	if (aliases !== void 0) for (const alias of Object.keys(aliases)) {
		const code = alias.charCodeAt(0);
		const target = decTable[aliases[alias].charCodeAt(0)];
		if (alias.length !== 1 || code > 127 || target === void 0 || target === -1) throw new Error(`alphabet: invalid alias ${alias}`);
		decTable[code] = target;
	}
	return {
		encode: (digits) => {
			const codes = new Uint8Array(digits.length);
			for (let i = 0; i < digits.length; i++) {
				const d = digits[i];
				const code = encTable[d];
				if (code === void 0) throw new Error(`alphabet.encode: invalid digit ${d}`);
				codes[i] = code;
			}
			return charcodesToString(codes);
		},
		decode: (input) => {
			astr("decode", input);
			const slen = input.length;
			const digits = new Uint8Array(slen);
			for (let i = 0; i < slen; i++) {
				const code = input.charCodeAt(i);
				const digit = code < 128 ? decTable[code] : -1;
				if (digit === -1) throw new Error(`Unknown letter "${input[i]}". Allowed: ${letters}`);
				digits[i] = digit;
			}
			return digits;
		}
	};
}
function unsafeWrapper(fn) {
	afn(fn);
	return function(...args) {
		try {
			return fn.apply(null, args);
		} catch (e) {}
	};
}
var base32nopad = freeze(() => bytesChain(radix2(5), alphabet("ABCDEFGHIJKLMNOPQRSTUVWXYZ234567")));
var base64nopad = freeze(() => bytesChain(radix2(6), alphabet("ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/")));
var BECH_ALPHABET = alphabet("qpzry9x8gf2tvdw0s3jn54khce6mua7l");
var BECH_UPPERCASE_PRINTABLE = /^[\x21-\x60\x7b-\x7e]+$/;
function assertBech32Printable(label, value) {
	for (let i = 0; i < value.length; i++) {
		const c = value.charCodeAt(i);
		if (c < 33 || c > 126) throw new Error(`${label}: printable ASCII expected`);
	}
}
function wordsToU8(words) {
	const len = words.length;
	const res = new Uint8Array(len);
	for (let i = 0; i < len; i++) {
		const w = words[i];
		if (w < 0 || w >= 32) throw new Error(`alphabet.encode: invalid digit ${w}`);
		res[i] = w;
	}
	return res;
}
var POLYMOD_GENERATORS = [
	996825010,
	642813549,
	513874426,
	0x3d4233dd,
	705979059
];
function bech32Polymod(pre) {
	const b = pre >> 25;
	let chk = (pre & 33554431) << 5;
	for (let i = 0; i < POLYMOD_GENERATORS.length; i++) if ((b >> i & 1) === 1) chk ^= POLYMOD_GENERATORS[i];
	return chk;
}
function bechChecksum(prefix, words, encodingConst = 1) {
	const len = prefix.length;
	let chk = 1;
	for (let i = 0; i < len; i++) {
		const c = prefix.charCodeAt(i);
		if (c < 33 || c > 126) throw new Error(`Invalid prefix (${prefix})`);
		chk = bech32Polymod(chk) ^ c >> 5;
	}
	chk = bech32Polymod(chk);
	for (let i = 0; i < len; i++) chk = bech32Polymod(chk) ^ prefix.charCodeAt(i) & 31;
	for (let v of words) chk = bech32Polymod(chk) ^ v;
	for (let i = 0; i < 6; i++) chk = bech32Polymod(chk);
	chk ^= encodingConst;
	const sum = new Uint8Array(6);
	for (let i = 0; i < 6; i++) sum[i] = chk >>> 5 * (5 - i) & 31;
	return BECH_ALPHABET.encode(sum);
}
function genBech32(encoding) {
	const ENCODING_CONST = encoding === "bech32" ? 1 : 734539939;
	const _words = radix2(5);
	const toWords = (from) => {
		abytes(from);
		const len = from.length;
		const res = new Array(Math.ceil(len * 8 / 5));
		let carry = 0;
		let pos = 0;
		let j = 0;
		for (let i = 0; i < len; i++) {
			carry = carry << 8 | from[i];
			pos += 8;
			for (; pos >= 5; pos -= 5) res[j++] = carry >> pos - 5 & 31;
		}
		if (pos > 0) res[j] = carry << 5 - pos & 31;
		return res;
	};
	const fromWords = (to) => {
		anumArr("radix2.decode", to);
		const len = to.length;
		const digits = new Uint8Array(len);
		for (let i = 0; i < len; i++) {
			const w = to[i];
			if (w < 0 || w >= 32) throw new Error(`convertRadix2: invalid word=${w}`);
			digits[i] = w;
		}
		return _words.decode(digits);
	};
	const fromWordsUnsafe = unsafeWrapper(fromWords);
	function encode(prefix, words, limit = 90) {
		astr("bech32.encode prefix", prefix);
		if (limit !== false) anumber(limit, "limit");
		if (isBytes(words)) words = u8ToNumArr(words);
		anumArr("bech32.encode", words);
		const plen = prefix.length;
		if (plen === 0) throw new TypeError(`Invalid prefix length ${plen}`);
		const actualLength = plen + 7 + words.length;
		if (limit !== false && actualLength > limit) throw new TypeError(`Length ${actualLength} exceeds limit ${limit}`);
		assertBech32Printable("bech32.encode prefix", prefix);
		const lowered = prefix.toLowerCase();
		const sum = bechChecksum(lowered, words, ENCODING_CONST);
		return `${lowered}1${BECH_ALPHABET.encode(wordsToU8(words))}${sum}`;
	}
	function decode(str, limit = 90) {
		astr("bech32.decode input", str);
		if (limit !== false) anumber(limit, "limit");
		const slen = str.length;
		if (slen < 8 || limit !== false && slen > limit) throw new TypeError(`invalid string length ${slen}, expected (8..${limit})`);
		const lowered = str.toLowerCase();
		if (str !== lowered) {
			if (!BECH_UPPERCASE_PRINTABLE.test(str)) {
				assertBech32Printable("bech32.decode input", str);
				throw new Error(`mixed-case string not allowed`);
			}
		}
		const sepIndex = lowered.lastIndexOf("1");
		if (sepIndex === 0 || sepIndex === -1) throw new Error(`invalid separator "1"`);
		const prefix = lowered.slice(0, sepIndex);
		const data = lowered.slice(sepIndex + 1);
		if (data.length < 6) throw new Error("invalid data length");
		const digits = BECH_ALPHABET.decode(data);
		const words = u8ToNumArr(digits, digits.length - 6);
		const sum = bechChecksum(prefix, words, ENCODING_CONST);
		if (!data.endsWith(sum)) throw new Error(`Invalid checksum in ${str}`);
		return {
			prefix,
			words
		};
	}
	function decodeToBytes(str, limit = 90) {
		const { prefix, words } = decode(str, limit);
		return {
			prefix,
			words,
			bytes: fromWords(words)
		};
	}
	function encodeFromBytes(prefix, bytes) {
		return encode(prefix, toWords(bytes));
	}
	return {
		encode,
		decode,
		encodeFromBytes,
		decodeToBytes,
		decodeUnsafe: unsafeWrapper(decode),
		fromWords,
		fromWordsUnsafe,
		toWords
	};
}
var bech32 = freeze(() => genBech32("bech32"));
export { isBytes$1 as _, scryptAsync as a, extract as c, abytes$1 as d, ahash as f, hexToBytes as g, concatBytes as h, scrypt as i, hkdf as l, bytesToHex as m, base64nopad as n, sha256 as o, anumber$1 as p, bech32 as r, expand as s, base32nopad as t, hmac as u, randomBytes as v };
