import { C as Refusal, n as begin, r as bytes, w as wordFor } from "./api.js";
import { a as show, c as say, d as visible, l as sizeText, o as countText, r as make, t as find } from "./dom.js";
import { a as newId, o as newSecret, r as hash, t as encode } from "./encoding.js";
import { a as run, i as pack, n as jobSize, r as newJob, t as isReport } from "./job.js";
import { r as openIndex, s as total } from "./list.js";
import { i as busy, n as trusted, r as Meter, t as beside } from "./trusted.js";
// src/ways.ts
var oldAfter = 36e5;
var copyTime = 9e5;
var slowDisk = 2e4;
var awake = 1e4;
var startTime = 15e3;
var SaveError = class extends Error {
	name = "SaveError";
};
async function streamer() {
	const registration = await navigator.serviceWorker.register(trusted.createScriptURL("/download.js"), {
		scope: "/download/",
		updateViaCache: "none"
	});
	const worker = registration.active ?? registration.waiting ?? registration.installing;
	if (worker === null) throw new SaveError("no worker");
	if (worker.state !== "activated") await new Promise((done, fail) => {
		const timer = setTimeout(() => fail(new SaveError("no worker")), startTime);
		worker.addEventListener("statechange", () => {
			if (worker.state === "activated") {
				clearTimeout(timer);
				done();
			}
		});
	});
	return worker;
}
function follow(port, { progress, signal }, ready) {
	return new Promise((done, fail) => {
		port.addEventListener("message", ({ data }) => {
			const report = isReport(data) ? data : {
				kind: "failed",
				problem: "unknown"
			};
			if (report.kind === "ready") ready();
			else if (report.kind === "progress") progress(report.done, report.waits);
			else if (report.kind === "done") done();
			else fail(new SaveError(report.kind === "failed" && !signal.aborted ? report.problem : "stopped"));
		});
	});
}
async function viaStream(job, watch) {
	const worker = await streamer();
	const { port1: port, port2: other } = new MessageChannel();
	const token = newId();
	const frame = document.createElement("iframe");
	frame.hidden = true;
	const over = follow(port, watch, () => {
		frame.src = `/download/${token}`;
		document.body.append(frame);
	});
	port.start();
	watch.signal.addEventListener("abort", () => port.postMessage("stop"));
	const timer = setInterval(() => worker.postMessage("awake"), awake);
	worker.postMessage({
		token,
		job
	}, [other]);
	try {
		await over;
	} finally {
		clearInterval(timer);
		setTimeout(() => frame.remove(), awake);
		port.close();
	}
}
function hand(file, name) {
	const link = document.createElement("a");
	link.href = URL.createObjectURL(file);
	link.download = name;
	document.body.append(link);
	link.click();
	link.remove();
	setTimeout(() => URL.revokeObjectURL(link.href), oldAfter);
}
async function viaDisk(job, watch) {
	const name = `sendroom-${Date.now()}-${newId()}`;
	const worker = new Worker(beside("./disk.js"), { type: "module" });
	const root = await navigator.storage.getDirectory();
	try {
		const over = follow(worker, watch, () => void 0);
		watch.signal.addEventListener("abort", () => worker.postMessage("stop"));
		worker.postMessage({
			name,
			job
		});
		await over;
	} catch (error) {
		await root.removeEntry(name).catch(() => void 0);
		throw error;
	} finally {
		worker.terminate();
	}
	const file = await (await root.getFileHandle(name)).getFile();
	if (file.size !== job.size) throw new SaveError("disk");
	hand(file, job.name);
	setTimeout(() => root.removeEntry(name).catch(() => void 0), copyTime + job.size / slowDisk);
}
async function viaMemory(job, { progress, signal }) {
	const parts = [];
	let done = 0;
	for await (const part of run(job, {
		signal,
		waits: () => progress(done, true)
	})) {
		parts.push(part);
		done += part.length;
		progress(done, false);
	}
	hand(new Blob(parts), job.name);
}
function save(job, way, watch) {
	return {
		stream: viaStream,
		disk: viaDisk,
		memory: viaMemory
	}[way](job, watch);
}
// src/save.ts
var memoryLimit = 268435456;
var spare = 67108864;
function streams(vendor = navigator.vendor) {
	return "serviceWorker" in navigator && !vendor.startsWith("Apple");
}
async function wayFor(size, streaming = streams()) {
	if (streaming && await streamer().catch(() => void 0) !== void 0) return "stream";
	if (await fits(size)) return "disk";
	return size <= memoryLimit ? "memory" : void 0;
}
async function fits(size) {
	try {
		await sweep();
		const { quota = 0, usage = 0 } = await navigator.storage.estimate();
		await navigator.storage.getDirectory();
		return quota - usage > size + spare;
	} catch {
		return false;
	}
}
async function sweep(now = Date.now()) {
	const root = await navigator.storage.getDirectory();
	for await (const name of root.keys()) {
		const [, made] = /^sendroom-(\d+)-/.exec(name) ?? [];
		if (made !== void 0 && now - Number(made) > 36e5) await root.removeEntry(name).catch(() => void 0);
	}
}
// src/ticket.ts
var name = (id) => `ticket-${id}`;
function ticketFor(id) {
	try {
		return sessionStorage.getItem(name(id)) ?? void 0;
	} catch {
		return;
	}
}
function takeTicket(id) {
	const ticket = ticketFor(id) ?? encode(newSecret());
	try {
		sessionStorage.setItem(name(id), ticket);
	} catch {}
	return ticket;
}
function proofOf({ link, access }, ticket) {
	return [
		link,
		access,
		ticket
	].filter((part) => part !== void 0).join(".");
}
// src/received.ts
var largestSealed = 8388608;
async function open(transfer, proof, identity) {
	if (transfer.indexSize > largestSealed) throw new Refusal("strange", 200);
	const sealed = await bytes({
		path: `transfers/${transfer.id}/index`,
		proof
	});
	return {
		transfer,
		index: await openIndex(sealed, identity)
	};
}
function draw({ transfer, index }, proof, problem, counted = () => void 0) {
	const files = pack(index.files);
	const source = {
		id: transfer.id,
		size: transfer.size - transfer.indexSize,
		identity: index.identity
	};
	const buttons = [];
	const going = make("div", {
		className: "progress",
		hidden: true
	});
	const start = async (chosen, archive) => {
		const way = await wayFor(jobSize(chosen));
		if (way === void 0) throw new SaveError("large");
		const ticket = takeTicket(transfer.id);
		const job = newJob({
			...source,
			ticket
		}, index.files, chosen, archive);
		const stop = new AbortController();
		const meter = new Meter("Opening");
		const cancel = make("button", {
			type: "button",
			className: "button plain"
		}, "Cancel");
		cancel.addEventListener("click", () => stop.abort());
		going.replaceChildren(meter.element, cancel);
		show(going, true);
		counted(await begin(transfer.id, proof(), hash(ticket)));
		const progress = (done, waits) => meter.set(done, job.size, waits);
		await busy(save(job, way, {
			progress,
			signal: stop.signal
		}));
		meter.set(job.size, job.size, false);
		const over = way === "stream" ? "Saved" : "Check your downloads for";
		going.replaceChildren(make("p", { role: "status" }, `${over} ${visible(job.name)}`));
	};
	const saves = (label, name, chosen, archive) => {
		const button = make("button", {
			type: "button",
			ariaLabel: name
		}, label);
		button.addEventListener("click", () => {
			problem.textContent = "";
			for (const one of buttons) one.disabled = true;
			start(chosen, archive).catch((error) => {
				show(going, false);
				const word = error instanceof SaveError ? error.message : wordFor(error);
				problem.textContent = word === "stopped" ? "" : say(word);
				show(find("#command", HTMLElement), word === "large");
			}).finally(() => {
				for (const one of buttons) one.disabled = false;
			});
		});
		buttons.push(button);
		return button;
	};
	const archive = `sendroom-${index.created.slice(0, 10)}.zip`;
	const row = (file) => {
		const button = saves("Save", `Save ${visible(file.path)}`, [file], archive);
		button.className = files.length === 1 ? "button" : "quiet";
		return make("li", {}, make("bdi", {}, visible(file.path)), make("span", { className: "figure" }, sizeText(file.size)), button);
	};
	const sum = `${countText(files.length, "file", "files")}, ${sizeText(total(index.files))}`;
	const head = make("div", { className: "row spread" }, make("p", { className: "figure" }, sum));
	const list = make("ul", { className: "files" }, ...files.map(row));
	if (files.length > 1) {
		const all = saves("Save all", "Save all files as an archive", files, archive);
		all.className = "button";
		head.append(all);
	}
	return make("div", { className: "progress" }, head, going, list);
}
export { sweep as a, ticketFor as i, open as n, proofOf as r, draw as t };
