import { a as show, c as say, d as visible, l as sizeText, o as countText, r as make, t as find } from "./dom.js";
import { i as busy, r as Meter, t as beside } from "./trusted.js";
// src/pick.ts
function fromInput(files) {
	return [...files].map((file) => ({
		path: file.webkitRelativePath || file.name,
		file
	}));
}
function fileOf(entry) {
	return new Promise((done, fail) => entry.file(done, fail));
}
async function entriesOf(directory) {
	const reader = directory.createReader();
	const all = [];
	while (true) {
		const some = await new Promise((done, fail) => reader.readEntries(done, fail));
		if (some.length === 0) return all;
		all.push(...some);
	}
}
function isFile(entry) {
	return entry.isFile;
}
function isDirectory(entry) {
	return entry.isDirectory;
}
async function walk(entry, above) {
	const path = above + entry.name;
	if (isFile(entry)) return [{
		path,
		file: await fileOf(entry)
	}];
	const found = [];
	if (isDirectory(entry)) for (const inside of await entriesOf(entry)) found.push(...await walk(inside, `${path}/`));
	return found;
}
async function fromDrop(dropped) {
	const entries = [...dropped.items].flatMap((item) => item.webkitGetAsEntry() ?? []);
	if (entries.length === 0) return fromInput(dropped.files);
	const found = [];
	for (const entry of entries) found.push(...await walk(entry, ""));
	return found;
}
function add(before, more) {
	const all = [...before];
	const names = new Set(before.map(({ path }) => path));
	for (const { path, file } of more) {
		const same = before.find((one) => one.path === path);
		if (same?.file.size === file.size && same.file.lastModified === file.lastModified) continue;
		let name = path;
		for (let number = 2; names.has(name); number += 1) name = path.replace(/(\.[^./]*)?$/, (ending) => ` ${number}${ending}`);
		names.add(name);
		all.push({
			path: name,
			file
		});
	}
	return all;
}
// src/sender.ts
var UploadError = class extends Error {
	name = "UploadError";
};
function start(order, meter) {
	const worker = new Worker(beside("./upload.js"), { type: "module" });
	return {
		sent: new Promise((done, fail) => {
			worker.addEventListener("message", ({ data }) => {
				if (data.kind === "progress") meter.set(data.done, data.all, data.waits);
				else if (data.kind === "sent") done(data);
				else fail(new UploadError(data.problem));
			});
			worker.addEventListener("error", () => fail(new UploadError("unknown")));
			worker.postMessage(order);
		}).finally(() => worker.terminate()),
		stop: () => worker.postMessage("stop")
	};
}
var Sender = class {
	#envelope = find(".envelope", HTMLElement);
	#empty = find("#empty", HTMLElement);
	#filled = find("#filled", HTMLElement);
	#going = find("#going", HTMLElement);
	#over = find("#over", HTMLElement);
	#list = find("#files", HTMLUListElement);
	#sum = find("#sum", HTMLElement);
	#problem = find("#problem", HTMLElement);
	#send = find("#send", HTMLButtonElement);
	#target;
	#arrived;
	#items = [];
	constructor(target, arrived) {
		this.#target = target;
		this.#arrived = arrived;
		this.#connect();
		this.#draw();
	}
	#connect() {
		for (const input of document.querySelectorAll("input[type=\"file\"]")) input.addEventListener("change", () => {
			this.#take(fromInput(input.files ?? []));
			input.value = "";
		});
		for (const button of document.querySelectorAll("button[data-for]")) {
			const input = find(`#${button.dataset["for"]}`, HTMLInputElement);
			show(button, !input.hasAttribute("webkitdirectory") || matchMedia("(pointer: fine)").matches);
			button.addEventListener("click", () => input.click());
		}
		addEventListener("dragover", (event) => {
			event.preventDefault();
			this.#envelope.toggleAttribute("data-over", this.#accepts);
		});
		addEventListener("dragleave", () => this.#envelope.removeAttribute("data-over"));
		addEventListener("drop", (event) => {
			event.preventDefault();
			this.#envelope.removeAttribute("data-over");
			if (event.dataTransfer !== null && this.#accepts) fromDrop(event.dataTransfer).then((items) => this.#take(items), () => {
				this.#problem.textContent = "These files cannot be read";
			});
		});
		find("#form", HTMLFormElement).addEventListener("submit", (event) => {
			event.preventDefault();
			this.#go().catch(() => void 0);
		});
		find("#more", HTMLButtonElement).addEventListener("click", () => {
			this.#items = [];
			show(this.#over, false);
			this.#draw();
		});
	}
	get #accepts() {
		return this.#going.hidden === true && this.#over.hidden === true;
	}
	#take(items) {
		this.#items = add(this.#items, items);
		this.#problem.textContent = "";
		this.#draw();
	}
	#draw() {
		const { length } = this.#items;
		const size = this.#items.reduce((sum, { file }) => sum + file.size, 0);
		show(this.#empty, length === 0);
		show(this.#filled, length > 0);
		this.#envelope.removeAttribute("data-closed");
		this.#sum.textContent = `${countText(length, "file", "files")}, ${sizeText(size)}`;
		this.#list.replaceChildren(...this.#items.map((item) => {
			const remove = make("button", {
				type: "button",
				className: "quiet"
			}, "Remove");
			remove.ariaLabel = `Remove ${visible(item.path)}`;
			remove.addEventListener("click", () => {
				this.#items = this.#items.filter((other) => other !== item);
				this.#draw();
				(this.#list.querySelector("button") ?? find("#choose", HTMLButtonElement)).focus();
			});
			return make("li", {}, make("bdi", {}, visible(item.path)), make("span", { className: "figure" }, sizeText(item.file.size)), remove);
		}));
	}
	async #go() {
		this.#problem.textContent = "";
		this.#send.disabled = true;
		const meter = new Meter("Sealing");
		const cancel = make("button", {
			type: "button",
			className: "button plain"
		}, "Cancel");
		try {
			const upload = start({
				items: this.#items,
				target: await this.#target()
			}, meter);
			cancel.addEventListener("click", upload.stop);
			show(this.#filled, false);
			this.#going.replaceChildren(meter.element, cancel);
			show(this.#going, true);
			this.#envelope.toggleAttribute("data-closed", true);
			const sent = await busy(upload.sent);
			this.#arrived(sent, find("#result", HTMLElement));
			show(this.#over, true);
			find("#done", HTMLElement).focus();
		} catch (error) {
			const word = error instanceof UploadError ? error.message : "unknown";
			this.#envelope.removeAttribute("data-closed");
			show(this.#filled, true);
			this.#problem.textContent = word === "stopped" ? "" : say(word);
		} finally {
			show(this.#going, false);
			this.#send.disabled = false;
		}
	}
};
export { Sender as t };
