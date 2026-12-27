import { c as chunkBytes, d as Decrypter, l as padded, m as chacha20poly1305, s as total, u as sealedBytes } from "./list.js";
import { l as hkdf, o as sha256 } from "./base.js";
import { S as ListError, r as bytes } from "./api.js";
// src/content.ts
var nonceBytes = 16;
var headerWindow = 8192;
var windowChunks = 64;
function headerEnd(start) {
	const text = new TextDecoder("latin1").decode(start);
	const line = text.indexOf("\n---");
	const end = text.indexOf("\n", line + 1) + 1;
	if (line < 0 || end === 0) throw new ListError("damaged");
	return end;
}
async function openContent(source, persistence = {}) {
	const { id, ticket, size, identity } = source;
	const path = `transfers/${id}/content`;
	const get = async (from, to) => {
		const call = {
			path,
			proof: ticket,
			range: [from, to],
			signal: persistence.signal
		};
		const part = await bytes(call, persistence);
		if (part.length !== to - from) throw new ListError("damaged");
		return part;
	};
	const start = await get(0, Math.min(headerWindow, size));
	const end = headerEnd(start);
	const decrypter = new Decrypter();
	decrypter.addIdentity(identity);
	const fileKey = await decrypter.decryptHeader(start.subarray(0, end)).catch((cause) => {
		throw new ListError("damaged", "", { cause });
	});
	const nonce = start.subarray(end, end + nonceBytes);
	const key = hkdf(sha256, fileKey, nonce, new TextEncoder().encode("payload"), 32);
	const first = end + nonceBytes;
	const chunks = Math.ceil((size - first) / sealedBytes);
	const open = (number, sealed) => {
		const place = new Uint8Array(12);
		new DataView(place.buffer).setBigUint64(3, BigInt(number));
		place[11] = number === chunks - 1 ? 1 : 0;
		try {
			return new Uint8Array(chacha20poly1305(key, place).decrypt(sealed));
		} catch (cause) {
			throw new ListError("damaged", "", { cause });
		}
	};
	async function* read(from, to) {
		const last = Math.ceil(to / chunkBytes);
		const window = (number) => {
			const until = Math.min(number + windowChunks, last);
			return number >= until ? void 0 : get(first + number * sealedBytes, Math.min(first + until * sealedBytes, size));
		};
		let next = window(Math.floor(from / chunkBytes));
		for (let number = Math.floor(from / chunkBytes); number < last; number += windowChunks) {
			const sealed = await next;
			next = window(number + windowChunks);
			next?.catch(() => void 0);
			if (sealed === void 0) return;
			for (let index = 0; index * sealedBytes < sealed.length; index += 1) {
				const at = (number + index) * chunkBytes;
				const part = open(number + index, sealed.subarray(index * sealedBytes, (index + 1) * sealedBytes)).subarray(Math.max(from - at, 0), Math.max(to - at, 0));
				if (part.length > 0) yield part;
			}
		}
	}
	return {
		length: size - first - chunks * (sealedBytes - chunkBytes),
		read
	};
}
// src/zip.ts
var small = 0xffffffff;
var encoder = new TextEncoder();
var table = Array.from({ length: 256 }, (_, index) => {
	let value = index;
	for (let bit = 0; bit < 8; bit += 1) value = value & 1 ? value >>> 1 ^ 0xedb88320 : value >>> 1;
	return value >>> 0;
});
function crc32(data, before = 0) {
	let value = ~before;
	for (const byte of data) value = (table[(value ^ byte) & 255] ?? 0) ^ value >>> 8;
	return ~value >>> 0;
}
function record(...fields) {
	const data = new DataView(new ArrayBuffer(fields.reduce((sum, [length]) => sum + length, 0)));
	let offset = 0;
	for (const [length, value] of fields) {
		if (length === 2) data.setUint16(offset, value, true);
		else if (length === 4) data.setUint32(offset, value, true);
		else data.setBigUint64(offset, BigInt(value), true);
		offset += length;
	}
	return new Uint8Array(data.buffer);
}
function join(...parts) {
	const all = new Uint8Array(parts.reduce((sum, { length }) => sum + length, 0));
	let offset = 0;
	for (const part of parts) {
		all.set(part, offset);
		offset += part.length;
	}
	return all;
}
function dosTime(modified) {
	const moment = new Date(modified ?? 0);
	const year = Math.min(Math.max(moment.getFullYear(), 1980), 2107);
	if (Number.isNaN(moment.getTime()) || year !== moment.getFullYear()) return [0, 33];
	return [moment.getHours() << 11 | moment.getMinutes() << 5 | moment.getSeconds() >> 1, year - 1980 << 9 | moment.getMonth() + 1 << 5 | moment.getDate()];
}
var flags = 2056;
function local({ file, name }) {
	const [time, date] = dosTime(file.modified);
	const large = file.size >= small;
	const extra = large ? record([2, 1], [2, 16], [8, 0], [8, 0]) : new Uint8Array(0);
	const sizes = large ? small : 0;
	return join(record([4, 67324752], [2, large ? 45 : 20], [2, flags], [2, 0], [2, time], [2, date]), record([4, 0], [4, sizes], [4, sizes], [2, name.length], [2, extra.length]), name, extra);
}
function descriptor(crc, size) {
	const wide = size >= small ? 8 : 4;
	return record([4, 0x8074b50], [4, crc], [wide, size], [wide, size]);
}
function central({ file, name, offset }, crc) {
	const [time, date] = dosTime(file.modified);
	const large = file.size >= small || offset >= small;
	const extra = large ? record([2, 1], [2, 24], [8, file.size], [8, file.size], [8, offset]) : new Uint8Array(0);
	const short = (value) => large ? small : value;
	return join(record([4, 33639248], [2, 768 | (large ? 45 : 20)], [2, large ? 45 : 20], [2, flags], [2, 0]), record([2, time], [2, date], [4, crc], [4, short(file.size)], [4, short(file.size)]), record([2, name.length], [2, extra.length], [2, 0], [2, 0], [2, 0], [4, 0x81a40000], [4, short(offset)]), name, extra);
}
function end(count, size, offset) {
	const large = count >= 65535 || size >= small || offset >= small;
	const plain = record([4, 0x6054b50], [4, 0], [2, large ? 65535 : count], [2, large ? 65535 : count], [4, large ? small : size], [4, large ? small : offset], [2, 0]);
	if (!large) return plain;
	return join(record([4, 0x6064b50], [8, 44], [2, 45], [2, 45], [4, 0], [4, 0], [8, count], [8, count], [8, size], [8, offset]), record([4, 0x7064b50], [4, 0], [8, offset + size], [4, 1]), plain);
}
function headers(files) {
	let offset = 0;
	return {
		all: files.map((file) => {
			const header = {
				file,
				name: encoder.encode(file.path),
				offset
			};
			offset += local(header).length + file.size + descriptor(0, file.size).length;
			return header;
		}),
		length: offset
	};
}
function zipSize(files) {
	const { all, length } = headers(files);
	const index = all.reduce((sum, header) => sum + central(header, 0).length, 0);
	return length + index + end(files.length, index, length).length;
}
async function* zip(files, read) {
	const { all, length } = headers(files);
	const index = [];
	for (const header of all) {
		const { start, size } = header.file;
		yield local(header);
		let crc = 0;
		if (size > 0) for await (const part of read(start, start + size)) {
			crc = crc32(part, crc);
			yield part;
		}
		yield descriptor(crc, size);
		index.push(central(header, crc));
	}
	const list = join(...index);
	yield list;
	yield end(files.length, list.length, length);
}
// src/job.ts
function pack(files) {
	let start = 0;
	return files.map((file) => {
		const packed = {
			...file,
			start
		};
		start += file.size;
		return packed;
	});
}
function jobSize(chosen) {
	const [first] = chosen;
	return chosen.length === 1 && first !== void 0 ? first.size : zipSize(chosen);
}
function newJob(source, all, chosen, archive) {
	const [first] = chosen;
	const alone = chosen.length === 1 && first !== void 0;
	return {
		source,
		length: padded(total(all)),
		name: alone ? first.path.split("/").at(-1) ?? "" : archive,
		size: jobSize(chosen),
		files: chosen,
		archive: !alone
	};
}
async function* run(job, persistence = {}) {
	const { length, read } = await openContent(job.source, persistence);
	if (length !== job.length) throw new ListError("damaged");
	if (job.archive) {
		yield* zip(job.files, read);
		return;
	}
	for (const { start, size } of job.files) if (size > 0) yield* read(start, start + size);
}
function isReport(value) {
	return typeof value === "object" && value !== null && "kind" in value;
}
export { run as a, pack as i, jobSize as n, newJob as r, isReport as t };
