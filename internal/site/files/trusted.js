import { l as sizeText, r as make, u as timeText } from "./dom.js";
// src/meter.ts
var Meter = class {
	element;
	#filled = make("div");
	#bar = make("div", { role: "progressbar" }, this.#filled);
	#text = make("p", { className: "figure" });
	#name;
	#first;
	constructor(name) {
		this.#name = name;
		this.#bar.ariaLabel = name;
		this.#bar.ariaValueMin = "0";
		this.#bar.ariaValueMax = "100";
		this.element = make("div", { className: "progress" }, this.#text, this.#bar);
		this.set(0, 0, false);
	}
	set(done, all, waits, now = performance.now()) {
		const part = all > 0 ? Math.min(done / all, 1) : 0;
		if (all > 0) this.#first ??= {
			at: now,
			done
		};
		this.#filled.style.transform = `scaleX(${part})`;
		this.#bar.ariaValueNow = String(Math.floor(part * 100));
		if (waits) {
			this.#first = void 0;
			this.#text.textContent = "Waiting for the connection";
			return;
		}
		const { at = now, done: before = done } = this.#first ?? {};
		const seconds = (now - at) / 1e3;
		const speed = seconds > 1 ? (done - before) / seconds : 0;
		const more = speed > 0 ? [`${sizeText(speed)}/s`, `${timeText((all - done) / speed)} left`] : [];
		const text = all > 0 ? `${Math.floor(part * 100)}% of ${sizeText(all)}` : this.#name;
		this.#text.textContent = [text, ...more].join(", ");
	}
};
async function busy(work) {
	const leave = (event) => event.preventDefault();
	let lock;
	let over = false;
	const drop = () => lock?.release().catch(() => void 0);
	const hold = () => {
		if (document.visibilityState === "visible" && "wakeLock" in navigator) navigator.wakeLock.request("screen").then((held) => {
			lock = held;
			if (over) drop();
		}, () => void 0);
	};
	hold();
	document.addEventListener("visibilitychange", hold);
	addEventListener("beforeunload", leave);
	try {
		return await work;
	} finally {
		document.removeEventListener("visibilitychange", hold);
		removeEventListener("beforeunload", leave);
		over = true;
		drop();
	}
}
// src/trusted.ts
var rules = { createScriptURL: (url) => url };
function policy(factory) {
	return factory?.createPolicy("sendroom", rules) ?? rules;
}
var trusted = policy(window.trustedTypes);
function beside(name) {
	return trusted.createScriptURL(new URL(name, import.meta.url).href);
}
export { busy as i, trusted as n, Meter as r, beside as t };
