/* empty css     */
import { _ as transfers, f as remove, w as wordFor } from "./api.js";
import { a as show, c as say, i as run, l as sizeText, o as countText, r as make, s as dateText, t as find } from "./dom.js";
import { t as connect } from "./account.js";
import { t as confirming } from "./confirm.js";
// src/pages/sent.ts
var list = find("#items", HTMLUListElement);
var state = find("#state", HTMLElement);
var problem = find("#problem", HTMLElement);
connect();
function describe(one) {
	if (one.received < one.size) return `${Math.floor(one.received / one.size * 100)}% arrived, until ${dateText(one.expires)}`;
	return `${one.limit > 0 ? `${one.used} of ${countText(one.limit, "download", "downloads")}` : countText(one.used, "download", "downloads")}, until ${dateText(one.expires)}`;
}
function draw(all) {
	list.replaceChildren(...all.map((one) => {
		const entry = make("li");
		const button = confirming("Delete", `Delete what was sent ${dateText(one.created)}`, (control) => {
			run(control, problem, async () => {
				await remove(`transfers/${one.id}`);
				entry.remove();
				show(state, list.children.length === 0);
			});
		});
		entry.append(make("div", {}, make("p", {}, `${dateText(one.created)}, ${sizeText(one.size)}`), make("p", { className: "muted figure" }, describe(one))), button);
		return entry;
	}));
	state.textContent = "Nothing sent";
	show(state, all.length === 0);
}
transfers().then((all) => draw(all.filter(({ request }) => request === "").reverse()), (error) => {
	show(state, false);
	problem.textContent = say(wordFor(error));
});
