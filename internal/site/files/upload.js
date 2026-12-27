import { C as Refusal, b as ChangedError, c as once, d as refusal, l as parse, o as insist, r as bytes, u as readTransfer, v as url, w as wordFor, x as Interruption } from "./api.js";
import { a as sealIndex, f as Encrypter, l as padded, o as seconds, p as identityToRecipient, s as total, t as newIndex } from "./list.js";
import { a as newId, n as enter, o as newSecret, r as hash, t as encode } from "./encoding.js";
// src/pace.ts
var firstBody = 1048576;
var smallestBody = 524288;
var shortTime = 2e3;
var longTime = 5e3;
var Pace = class {
	#most;
	body = firstBody;
	constructor(most) {
		this.#most = most;
	}
	sent(size, took) {
		if (took > longTime) this.slower();
		else if (took < shortTime && size === this.body) this.body = Math.min(2 * this.body, this.#most);
	}
	slower() {
		this.body = Math.max(this.body / 2, smallestBody);
	}
	tooLarge() {
		if (this.body <= smallestBody) return false;
		this.slower();
		this.#most = this.body;
		return true;
	}
};
// src/upload.ts
var pieceBytes = 16777216;
var readBytes = 1048576;
var quiet = 9e4;
function contentOf(items, size) {
	let number = 0;
	let offset = 0;
	let given = 0;
	return new ReadableStream({ async pull(controller) {
		while (number < items.length && offset >= (items[number]?.file.size ?? 0)) {
			number += 1;
			offset = 0;
		}
		const item = items[number];
		let block;
		if (item === void 0) block = new Uint8Array(Math.min(readBytes, size - given));
		else {
			const end = Math.min(offset + readBytes, item.file.size);
			block = await read(item, offset, end);
			offset = end;
		}
		given += block.length;
		if (block.length > 0) controller.enqueue(block);
		if (given >= size) controller.close();
	} }, { highWaterMark: 0 });
}
async function read({ path, file }, from, to) {
	try {
		const block = new Uint8Array(await file.slice(from, to).arrayBuffer());
		if (block.length === to - from) return block;
	} catch (cause) {
		throw new ChangedError(path, { cause });
	}
	throw new ChangedError(path);
}
function pieces(start, stream) {
	const reader = stream.getReader();
	let rest = start;
	return async (into) => {
		let filled = 0;
		while (filled < into.length) {
			rest ??= (await reader.read()).value;
			if (rest === void 0) break;
			const part = rest.subarray(0, into.length - filled);
			into.set(part, filled);
			filled += part.length;
			rest = part.length < rest.length ? rest.subarray(part.length) : void 0;
		}
		return into.subarray(0, filled);
	};
}
function patch(sending, offset, body) {
	const { id, proof, size, progress, persistence } = sending;
	return new Promise((done, fail) => {
		const request = new XMLHttpRequest();
		let watch = setTimeout(() => request.abort(), quiet);
		const moves = () => {
			clearTimeout(watch);
			watch = setTimeout(() => request.abort(), quiet);
		};
		const stop = () => request.abort();
		request.open("PATCH", url(`transfers/${id}/upload`));
		request.setRequestHeader("Authorization", `Bearer ${proof}`);
		request.setRequestHeader("Upload-Offset", String(offset));
		request.setRequestHeader("Content-Type", "application/octet-stream");
		request.upload.addEventListener("progress", ({ loaded }) => {
			moves();
			progress({
				done: offset + loaded,
				all: size,
				waits: false
			});
		});
		request.addEventListener("loadend", () => {
			clearTimeout(watch);
			persistence.signal?.removeEventListener("abort", stop);
			if (request.status === 0) fail(new Interruption("the connection broke"));
			else if (request.status === 200) try {
				done(readTransfer(parse(new TextEncoder().encode(request.responseText))));
			} catch (error) {
				fail(error);
			}
			else {
				const after = request.getResponseHeader("Retry-After");
				fail(refusal(request.status, request.responseText, after));
			}
		});
		persistence.signal?.addEventListener("abort", stop);
		request.send(body);
	});
}
async function stateOf({ id, proof, persistence }) {
	return readTransfer(parse(await once({
		path: `transfers/${id}/upload`,
		proof,
		signal: persistence.signal
	})));
}
async function place(sending, pace, start, piece) {
	const end = start + piece.length;
	let received = start;
	let state;
	await insist(async (moved) => {
		while (received < end) {
			const from = received - start;
			const body = piece.subarray(from, from + pace.body);
			const began = performance.now();
			try {
				state = await patch(sending, received, body);
				pace.sent(body.length, performance.now() - began);
			} catch (error) {
				if (isTooLarge(error) && pace.tooLarge()) continue;
				pace.slower();
				const broken = error instanceof Interruption;
				if (!broken && !(error instanceof Refusal && error.kind === "offset")) throw error;
				state = await stateOf(sending);
				if (broken && state.received === received) throw error;
			}
			if (state.received <= received || state.received > end) throw new Refusal("strange", 200);
			received = state.received;
			moved();
		}
	}, {
		...sending.persistence,
		waits: () => sending.progress({
			done: received,
			all: sending.size,
			waits: true
		})
	});
	return state;
}
function isTooLarge(error) {
	return error instanceof Refusal && error.status === 413 && error.kind === "strange";
}
async function announce(target, id, sizes, access) {
	const own = target.kind === "link";
	await bytes({
		method: "PUT",
		path: own ? `transfers/${id}` : `requests/${target.id}/transfers/${id}`,
		...!own && { proof: target.proof },
		json: own ? {
			...sizes,
			access_hash: hash(access),
			keep: target.keep,
			downloads: target.downloads
		} : sizes
	});
}
async function upload({ items, target }, progress, persistence = {}) {
	const files = items.map(({ path, file }) => ({
		path,
		size: file.size,
		modified: seconds(new Date(file.lastModified))
	}));
	const secret = newSecret();
	const room = await enter(secret, target.kind === "link" ? target.password : "");
	const index = await newIndex(files, new Date());
	const outside = target.kind === "link" ? await identityToRecipient(room.identity) : target.recipient;
	const list = await sealIndex(index, outside);
	const sealer = new Encrypter();
	sealer.addRecipient(await identityToRecipient(index.identity));
	const length = padded(total(files));
	const sealed = await sealer.encrypt(contentOf(items, length));
	const id = newId();
	const proof = encode(newSecret());
	const size = list.length + sealed.size(length);
	const sending = {
		id,
		proof,
		size,
		progress,
		persistence
	};
	await announce(target, id, {
		size,
		index_size: list.length,
		upload_hash: hash(proof)
	}, room.access);
	const take = pieces(list, sealed);
	const pace = new Pace(pieceBytes);
	let state;
	let start = 0;
	try {
		const blocks = [new Uint8Array(pieceBytes), new Uint8Array(pieceBytes)];
		let turn = 0;
		for (let next = take(blocks[0]);;) {
			const piece = await next;
			if (piece.length === 0) break;
			turn = 1 - turn;
			next = take(turn === 0 ? blocks[0] : blocks[1]);
			next.catch(() => void 0);
			state = await place(sending, pace, start, piece);
			start += piece.length;
		}
	} catch (error) {
		if (error instanceof ChangedError || persistence.signal?.aborted) await once({
			method: "DELETE",
			path: `transfers/${id}`,
			proof
		}).catch(() => void 0);
		throw error;
	}
	if (state === void 0 || state.received !== state.size) throw new Refusal("strange", 200);
	return {
		id,
		secret,
		expires: state.expires
	};
}
// src/upload.worker.ts
var stop = new AbortController();
function report(message) {
	postMessage(message);
}
addEventListener("message", ({ data }) => {
	if (data === "stop") {
		stop.abort();
		return;
	}
	upload(data, (state) => report({
		kind: "progress",
		...state
	}), { signal: stop.signal }).then((sent) => report({
		kind: "sent",
		...sent
	}), (error) => report({
		kind: "failed",
		problem: wordFor(error)
	}));
});
