import { a as scryptAsync, h as concatBytes, l as hkdf, m as bytesToHex, o as sha256, r as bech32, t as base32nopad, v as randomBytes } from "./base.js";
// src/encoding.ts
var secretBytes = 32;
var idBytes = 16;
var encoder = new TextEncoder();
var password = {
	N: 1 << 17,
	r: 8,
	p: 1,
	dkLen: secretBytes
};
function encode(data) {
	return base32nopad.encode(data).toLowerCase();
}
function decode(text, length) {
	try {
		const data = base32nopad.decode(text.toUpperCase());
		return data.length === length && encode(data) === text.toLowerCase() ? data : void 0;
	} catch {
		return;
	}
}
function newSecret() {
	return randomBytes(secretBytes);
}
function newId() {
	return encode(randomBytes(idBytes));
}
function isId(text) {
	return decode(text, idBytes) !== void 0;
}
function readSecret(text) {
	return decode(text, secretBytes);
}
function hash(proof) {
	return bytesToHex(sha256(encoder.encode(proof)));
}
async function enter(secret, typed = "") {
	const label = (name) => encoder.encode(`sendroom/v1/${name}`);
	let material = secret;
	if (typed !== "") {
		const salt = concatBytes(label("password"), secret);
		material = concatBytes(secret, await scryptAsync(typed.normalize("NFC"), salt, password));
	}
	const derive = (name, from = material) => hkdf(sha256, from, void 0, label(name), secretBytes);
	return {
		link: encode(derive("link", secret)),
		access: encode(derive("access")),
		identity: bech32.encodeFromBytes("AGE-SECRET-KEY-PQ-", derive("identity")).toUpperCase()
	};
}
export { newId as a, isId as i, enter as n, newSecret as o, hash as r, readSecret as s, encode as t };
