/* empty css     */
import { _ as transfers, f as remove, i as createRequest, p as requests, t as account, w as wordFor } from "./api.js";
import { a as show, c as say, i as run, l as sizeText, n as linkField, o as countText, r as make, s as dateText, t as find } from "./dom.js";
import { a as newId, n as enter, o as newSecret, r as hash } from "./encoding.js";
import { n as write } from "./link.js";
import { i as sealCard, p as identityToRecipient } from "./list.js";
import { t as connect } from "./account.js";
import { t as confirming } from "./confirm.js";
// src/pages/requests.ts
var form = find("form", HTMLFormElement);
var title = find("#title", HTMLInputElement);
var keep = find("#keep", HTMLSelectElement);
var size = find("#size", HTMLSelectElement);
var count = find("#count", HTMLSelectElement);
var button = find("#make", HTMLButtonElement);
var problem = find("#problem", HTMLElement);
var made = find("#made", HTMLElement);
var list = find("#items", HTMLUListElement);
var state = find("#state", HTMLElement);
connect();
account().then(({ longest }) => {
	for (const option of [...keep.options]) if (Number(option.value) > longest) option.remove();
}, () => void 0);
async function create() {
	const id = newId();
	const [outside, inside] = [newSecret(), newSecret()];
	const [give, own] = await Promise.all([enter(outside), enter(inside)]);
	const card = {
		recipient: await identityToRecipient(own.identity),
		title: title.value.trim()
	};
	const sealed = await sealCard(card, await identityToRecipient(give.identity));
	await createRequest(id, {
		send_hash: hash(give.access),
		inbox_hash: hash(own.access),
		card: btoa(String.fromCharCode(...sealed)),
		keep: Number(keep.value),
		bytes: Number(size.value),
		transfers: Number(count.value)
	});
	const address = (kind, secret) => write(location.origin, {
		kind,
		id,
		secret,
		password: false
	});
	made.replaceChildren(make("h2", {}, "Link to give away"), linkField("Link to give away", address("r", outside)), make("h2", {}, "Your inbox. Keep this link"), linkField("Your inbox", address("i", inside)));
	show(made, true);
	title.value = "";
	await load();
}
function draw(all, arrived) {
	list.replaceChildren(...all.map((one) => {
		const entry = make("li");
		const inside = arrived.get(one.id) ?? 0;
		const until = `${one.expires.getTime() <= Date.now() ? "Closed" : "Open until"} ${dateText(one.expires)}`;
		const remover = confirming("Delete", `Delete the request of ${dateText(one.created)}`, (control) => {
			run(control, problem, async () => {
				await remove(`requests/${one.id}`);
				entry.remove();
				show(state, list.children.length === 0);
			});
		});
		entry.append(make("div", {}, make("p", {}, `${dateText(one.created)}, ${countText(inside, "upload", "uploads")}`), make("p", { className: "muted figure" }, `${until}, ${sizeText(one.bytes)} at most`)), remover);
		return entry;
	}));
	state.textContent = "No requests";
	show(state, all.length === 0);
}
async function load() {
	const [all, inside] = await Promise.all([requests(), transfers()]);
	const arrived = new Map();
	for (const { request } of inside) arrived.set(request, (arrived.get(request) ?? 0) + 1);
	draw(all.reverse(), arrived);
}
form.addEventListener("submit", (event) => {
	event.preventDefault();
	run(button, problem, create);
});
load().catch((error) => {
	show(state, false);
	problem.textContent = say(wordFor(error));
});
