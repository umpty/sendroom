// src/problem.ts
var Refusal = class extends Error {
	name = "Refusal";
	kind;
	status;
	after;
	constructor(kind, status, after = 0, options) {
		super(`${status} ${kind}`, options);
		this.kind = kind;
		this.status = status;
		this.after = after;
	}
};
var Interruption = class extends Error {
	name = "Interruption";
};
var ListError = class extends Error {
	name = "ListError";
	problem;
	path;
	constructor(problem, path = "", options) {
		super(`${problem} ${path}`.trim(), options);
		this.problem = problem;
		this.path = path;
	}
};
var ChangedError = class extends Error {
	name = "ChangedError";
};
function wordFor(error) {
	if (error instanceof Refusal) return error.kind;
	if (error instanceof ListError) return error.path === "" ? `list-${error.problem}` : `list-${error.problem}:${error.path}`;
	if (error instanceof ChangedError) return `changed:${error.message}`;
	if (error instanceof Interruption) return "offline";
	return error instanceof DOMException && error.name === "QuotaExceededError" ? "disk" : "unknown";
}
// src/record.ts
function isRecord(value) {
	return typeof value === "object" && value !== null && !Array.isArray(value);
}
// src/api.ts
var prefix = "/api/v1/";
var answerTime = 6e4;
var firstPause = 500;
var longestPause = 3e4;
var longestTry = 12e4;
var patience = 9e5;
function headers({ proof, json, range }) {
	return {
		...proof !== void 0 && { Authorization: `Bearer ${proof}` },
		...json !== void 0 && { "Content-Type": "application/json" },
		...range !== void 0 && { Range: `bytes=${range[0]}-${range[1] - 1}` }
	};
}
function url(path) {
	return prefix + path;
}
function refusal(status, text, retryAfter) {
	let value;
	try {
		value = JSON.parse(text);
	} catch {
		value = void 0;
	}
	const type = isRecord(value) && typeof value["type"] === "string" ? value["type"] : "";
	const kind = /^urn:sendroom:([a-z-]+)$/.exec(type)?.[1];
	if (kind === void 0 && [
		408,
		429,
		502,
		503,
		504
	].includes(status)) return new Interruption(`${status}`);
	const after = Math.min(Number(retryAfter) || 0, longestPause / 1e3) * 1e3;
	return new Refusal(kind ?? "strange", status, after);
}
async function once(call) {
	const limit = AbortSignal.timeout(answerTime);
	const signal = call.signal === void 0 ? limit : AbortSignal.any([call.signal, limit]);
	try {
		const response = await fetch(url(call.path), {
			method: call.method ?? "GET",
			headers: headers(call),
			signal,
			cache: "no-store",
			...call.json !== void 0 && { body: JSON.stringify(call.json) }
		});
		const body = new Uint8Array(await response.arrayBuffer());
		if (response.ok) return body;
		const text = new TextDecoder().decode(body);
		throw refusal(response.status, text, response.headers.get("Retry-After"));
	} catch (cause) {
		if (cause instanceof Refusal || cause instanceof Interruption) throw cause;
		call.signal?.throwIfAborted();
		throw new Interruption("the connection broke", { cause });
	}
}
function passes(error) {
	return error instanceof Interruption || error instanceof Refusal && ["busy", "too-slow"].includes(error.kind);
}
async function insist(attempt, { signal, patience: limit = patience, waits } = {}) {
	let spent = 0;
	let pause = firstPause;
	const progress = () => {
		spent = 0;
		pause = firstPause;
	};
	while (true) {
		const began = Date.now();
		try {
			return await attempt(progress);
		} catch (error) {
			signal?.throwIfAborted();
			const wait = Math.max(pause, error instanceof Refusal ? error.after : 0);
			spent += Math.min(Date.now() - began, longestTry) + wait;
			if (!passes(error) || spent > limit) throw error;
			waits?.(error);
			await sleep(wait * (1 + Math.random() / 4), signal);
			pause = Math.min(pause * 2, longestPause);
		}
	}
}
function sleep(time, signal) {
	return new Promise((done) => {
		const ends = new AbortController();
		const end = () => {
			clearTimeout(timer);
			ends.abort();
			done();
		};
		const timer = setTimeout(end, time);
		globalThis.addEventListener("online", end, { signal: ends.signal });
		signal?.addEventListener("abort", end, { signal: ends.signal });
	});
}
function bytes(call, persistence = {}) {
	return insist(() => once(call), {
		...persistence,
		signal: call.signal
	});
}
async function ask(call) {
	return parse(await bytes(call));
}
function parse(answer) {
	let value;
	try {
		value = JSON.parse(new TextDecoder().decode(answer));
	} catch (cause) {
		throw new Refusal("strange", 200, 0, { cause });
	}
	if (!isRecord(value)) throw new Refusal("strange", 200);
	return value;
}
function text(value, name) {
	const found = value[name];
	if (typeof found !== "string") throw new Refusal("strange", 200);
	return found;
}
function number(value, name) {
	const found = value[name];
	if (typeof found !== "number") throw new Refusal("strange", 200);
	return found;
}
function readTransfer(value) {
	return {
		id: text(value, "id"),
		request: value["request"] === void 0 ? "" : text(value, "request"),
		size: number(value, "size"),
		indexSize: number(value, "index_size"),
		received: number(value, "received"),
		created: new Date(text(value, "created")),
		expires: new Date(text(value, "expires")),
		limit: number(value, "limit"),
		used: number(value, "used")
	};
}
function readRequest(value) {
	return {
		id: text(value, "id"),
		created: new Date(text(value, "created")),
		expires: new Date(text(value, "expires")),
		keep: number(value, "keep"),
		bytes: number(value, "bytes"),
		transfers: number(value, "transfers")
	};
}
async function pages(path, name, read, proof) {
	const all = [];
	let after = "";
	do {
		const page = await ask({
			path: `${path}?after=${after}`,
			...proof !== void 0 && { proof }
		});
		const entries = page[name];
		if (!Array.isArray(entries) || !entries.every(isRecord)) throw new Refusal("strange", 200);
		all.push(...entries.map(read));
		after = page["next"] === void 0 ? "" : text(page, "next");
	} while (after !== "");
	return all;
}
async function readAccount(answer) {
	const value = await answer;
	return {
		name: text(value, "name"),
		longest: number(value, "longest"),
		room: number(value, "room")
	};
}
function signIn(key) {
	return readAccount(ask({
		method: "POST",
		path: "session",
		json: { key }
	}));
}
function account() {
	return readAccount(ask({ path: "session" }));
}
async function signOut() {
	await bytes({
		method: "DELETE",
		path: "session"
	});
}
function transfers() {
	return pages("transfers", "transfers", readTransfer);
}
function requests() {
	return pages("requests", "requests", readRequest);
}
function inbox(id, proof) {
	return pages(`requests/${id}/transfers`, "transfers", readTransfer, proof);
}
async function transfer(id, proof) {
	return readTransfer(await ask({
		path: `transfers/${id}`,
		proof
	}));
}
async function remove(path, proof) {
	await bytes({
		method: "DELETE",
		path,
		...proof !== void 0 && { proof }
	});
}
async function createRequest(id, json) {
	return readRequest(await ask({
		method: "PUT",
		path: `requests/${id}`,
		json
	}));
}
async function invitation(id, proof) {
	const value = await ask({
		path: `requests/${id}/invitation`,
		proof
	});
	return {
		card: Uint8Array.from(atob(text(value, "card")), (letter) => letter.charCodeAt(0)),
		expires: new Date(text(value, "expires")),
		bytes: number(value, "bytes"),
		transfers: number(value, "transfers")
	};
}
async function begin(id, proof, ticketHash) {
	return readTransfer(await ask({
		method: "PUT",
		path: `transfers/${id}/downloads/${ticketHash}`,
		proof
	}));
}
export { Refusal as C, ListError as S, transfers as _, inbox as a, ChangedError as b, once as c, refusal as d, remove as f, transfer as g, signOut as h, createRequest as i, parse as l, signIn as m, begin as n, insist as o, requests as p, bytes as r, invitation as s, account as t, readTransfer as u, url as v, wordFor as w, Interruption as x, isRecord as y };
