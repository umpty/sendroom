/* empty css     */
import { a as inbox, f as remove, w as wordFor } from "./api.js";
import { a as show, c as say, i as run, o as countText, r as make, s as dateText, t as find } from "./dom.js";
import { n as enter } from "./encoding.js";
import { t as read } from "./link.js";
import { a as sweep, n as open, t as draw } from "./received.js";
import { t as confirming } from "./confirm.js";
// src/pages/inbox.ts
var state = find("#state", HTMLElement);
var problem = find("#problem", HTMLElement);
var list = find("#items", HTMLElement);
async function load() {
	const link = read(new URL(location.href));
	if (typeof link === "string") {
		problem.textContent = say(link);
		return;
	}
	const { access, identity } = await enter(link.secret);
	const all = await inbox(link.id, access);
	const complete = all.filter(({ received, size }) => received === size);
	for (const one of complete.reverse()) {
		const trouble = make("p", {
			className: "problem",
			role: "alert"
		});
		const envelope = make("section", { className: "envelope" });
		const deleter = confirming("Delete", `Delete what arrived ${dateText(one.created)}`, (control) => {
			run(control, trouble, async () => {
				await remove(`transfers/${one.id}`, access);
				envelope.remove();
			});
		});
		const head = make("h2", {}, dateText(one.created));
		envelope.append(make("div", { className: "row spread" }, head, deleter), trouble);
		list.append(envelope);
		try {
			envelope.append(draw(await open(one, access, identity), () => access, trouble));
		} catch (error) {
			trouble.textContent = say(wordFor(error));
		}
		envelope.append(make("p", {}, `Until ${dateText(one.expires)}`));
	}
	const arriving = all.length - complete.length;
	state.textContent = (arriving > 0 ? `${countText(arriving, "upload", "uploads")} on the way` : "") || (complete.length === 0 ? "Nothing arrived yet" : "");
}
load().catch((error) => {
	state.textContent = "";
	problem.textContent = say(wordFor(error));
}).finally(() => show(state, state.textContent !== ""));
addEventListener("hashchange", () => location.reload());
sweep().catch(() => void 0);
