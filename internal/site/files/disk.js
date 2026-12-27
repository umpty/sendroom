import { i as run } from "./job.js";
import { w as wordFor } from "./api.js";
// src/disk.worker.ts
var stop = new AbortController();
function report(message) {
	postMessage(message);
}
function isOpener(value) {
	return "createSyncAccessHandle" in value;
}
async function write(name, job) {
	const entry = await (await navigator.storage.getDirectory()).getFileHandle(name, { create: true });
	if (!isOpener(entry)) throw new Error("no access");
	const handle = await entry.createSyncAccessHandle();
	let done = 0;
	let told = 0;
	const waits = () => report({
		kind: "progress",
		done,
		waits: true
	});
	try {
		handle.truncate(0);
		report({ kind: "ready" });
		for await (const part of run(job, {
			signal: stop.signal,
			waits
		})) {
			if (handle.write(part, { at: done }) !== part.length) throw new DOMException("the disk is full", "QuotaExceededError");
			done += part.length;
			if (Date.now() - told > 200) {
				told = Date.now();
				report({
					kind: "progress",
					done,
					waits: false
				});
			}
		}
		handle.flush();
	} finally {
		handle.close();
	}
	report({ kind: "done" });
}
addEventListener("message", ({ data }) => {
	if (data === "stop") {
		stop.abort();
		return;
	}
	write(data.name, data.job).catch((error) => {
		report({
			kind: "failed",
			problem: wordFor(error)
		});
	});
});
