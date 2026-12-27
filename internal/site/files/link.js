import { i as isId, s as readSecret, t as encode } from "./encoding.js";
// src/link.ts
function write(origin, { kind, id, secret, password }) {
	return `${origin}/${kind}/${id}#${password ? "p" : "k"}${encode(secret)}`;
}
function read(address) {
	const [, kind, id = ""] = address.pathname.toLowerCase().split("/");
	const mark = address.hash.slice(1, 2).toLowerCase();
	const secret = readSecret(address.hash.slice(2));
	if (kind !== "t" && kind !== "r" && kind !== "i" || !isId(id) || mark === "") return "damaged";
	if (mark !== "k" && mark !== "p") return "newer";
	if (secret === void 0 || mark === "p" && kind !== "t") return "damaged";
	return {
		kind,
		id,
		secret,
		password: mark === "p"
	};
}
export { write as n, read as t };
