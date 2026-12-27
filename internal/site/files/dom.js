import { w as wordFor } from "./api.js";
// src/texts.ts
var problems = {
	"sign-in": "Signed out. Sign in again",
	denied: "The link is damaged",
	"wrong-password": "Wrong password",
	key: "Unknown key",
	insecure: "This page needs HTTPS",
	gone: "Nothing is here any more",
	"used-up": "No downloads left",
	closed: "The request is closed",
	"not-complete": "The upload is not complete yet",
	"no-room": "The server is full",
	"key-full": "No room left for this",
	"request-full": "The request takes no more",
	"too-large": "Too large for the server",
	"too-many-tries": "Too many tries. Wait some minutes",
	offline: "No connection",
	disk: "Not enough room on this device",
	large: "Too large for this browser",
	damaged: "The link is damaged",
	newer: "The link needs a newer version",
	"list-damaged": "The files are damaged",
	"list-newer": "The files need a newer version",
	"list-name": "This name cannot be sent",
	"list-twice": "This name is there twice",
	"list-many": "Too many files. The most is 10,000",
	"list-long": "The names are too long",
	"list-large": "Too large",
	changed: "This file changed. Choose it again"
};
var unknown = "Something failed";
function say(word) {
	const at = word.indexOf(":");
	const text = problems[at < 0 ? word : word.slice(0, at)] ?? unknown;
	return at < 0 ? text : `${text}: ${visible(word.slice(at + 1))}`;
}
function visible(text) {
	return text.replace(/[\p{Cc}\p{Cf}\p{Cs}\p{Co}\p{Zl}\p{Zp}\u115f\u1160\u3164\uffa0\u2800]/gu, (letter) => `\\u{${letter.codePointAt(0)?.toString(16)}}`);
}
var units = [
	"B",
	"kB",
	"MB",
	"GB",
	"TB",
	"PB"
];
function sizeText(bytes) {
	let value = bytes;
	let unit = 0;
	while (value >= 999.95 && unit < units.length - 1) {
		value /= 1e3;
		unit += 1;
	}
	return `${unit === 0 ? value : value.toFixed(1)} ${units[unit]}`;
}
function countText(count, one, many) {
	return count === 1 ? `1 ${one}` : `${count.toLocaleString()} ${many}`;
}
function dateText(moment) {
	return moment.toLocaleString(void 0, {
		dateStyle: "medium",
		timeStyle: "short"
	});
}
function timeText(seconds) {
	if (seconds < 60) return `${Math.ceil(seconds)} s`;
	const minutes = Math.ceil(seconds / 60);
	return minutes < 60 ? `${minutes} min` : `${Math.floor(minutes / 60)} h ${minutes % 60} min`;
}
// src/dom.ts
function find(selector, type) {
	const element = document.querySelector(selector);
	if (!(element instanceof type)) throw new Error(`the page has no ${selector}`);
	return element;
}
function make(tag, properties = {}, ...inside) {
	const element = Object.assign(document.createElement(tag), properties);
	element.append(...inside);
	return element;
}
function show(element, shown) {
	element.hidden = !shown;
}
function run(control, problem, work) {
	control.disabled = true;
	problem.textContent = "";
	work().catch((error) => {
		problem.textContent = say(wordFor(error));
	}).finally(() => {
		control.disabled = false;
	});
}
async function copy(text, control) {
	const before = control.textContent;
	await navigator.clipboard.writeText(text);
	control.textContent = "Copied";
	setTimeout(() => {
		control.textContent = before;
	}, 2e3);
}
function linkField(label, address) {
	const input = make("input", {
		readOnly: true,
		value: address,
		ariaLabel: label
	});
	input.addEventListener("focus", () => input.select());
	const copying = make("button", {
		type: "button",
		className: "button"
	}, "Copy");
	copying.addEventListener("click", () => {
		copy(address, copying).catch(() => input.select());
	});
	const field = make("div", {}, input, copying);
	field.dataset["link"] = "";
	if ("share" in navigator && matchMedia("(pointer: coarse)").matches) {
		const sharing = make("button", {
			type: "button",
			className: "button plain"
		}, "Share");
		sharing.addEventListener("click", () => {
			navigator.share({ url: address }).catch(() => void 0);
		});
		field.append(sharing);
	}
	return field;
}
export { show as a, say as c, visible as d, run as i, sizeText as l, linkField as n, countText as o, make as r, dateText as s, find as t, timeText as u };
