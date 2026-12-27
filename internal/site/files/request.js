/* empty css     */
import { s as invitation, w as wordFor } from "./api.js";
import { a as show, c as say, d as visible, l as sizeText, s as dateText, t as find } from "./dom.js";
import { n as enter } from "./encoding.js";
import { t as read } from "./link.js";
import { n as openCard } from "./list.js";
import { t as Sender } from "./sender.js";
// src/pages/request.ts
var state = find("#state", HTMLElement);
var refused = find("#refused", HTMLElement);
var envelope = find(".envelope", HTMLElement);
var title = find("#title", HTMLElement);
var until = find("#until", HTMLElement);
async function load() {
	const link = read(new URL(location.href));
	if (typeof link === "string") {
		refused.textContent = say(link);
		return;
	}
	const { access, identity } = await enter(link.secret);
	const asked = await invitation(link.id, access);
	const card = await openCard(asked.card, identity);
	if (card.title !== "") {
		title.textContent = visible(card.title);
		document.title = `${visible(card.title)} - sendroom`;
	}
	until.textContent = `Open until ${dateText(asked.expires)}, room for ${sizeText(asked.bytes)}`;
	show(envelope, true);
	new Sender(async () => ({
		kind: "request",
		id: link.id,
		proof: access,
		recipient: card.recipient
	}), (_, result) => result.replaceChildren());
}
load().catch((error) => {
	refused.textContent = say(wordFor(error));
}).finally(() => show(state, false));
addEventListener("hashchange", () => location.reload());
