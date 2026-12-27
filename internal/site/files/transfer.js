/* empty css     */
import { g as transfer, w as wordFor } from "./api.js";
import { a as show, c as say, o as countText, s as dateText, t as find } from "./dom.js";
import { n as enter } from "./encoding.js";
import { t as read } from "./link.js";
import { a as sweep, i as ticketFor, n as open, r as proofOf, t as draw } from "./received.js";
// src/pages/transfer.ts
var envelope = find(".envelope", HTMLElement);
var state = find("#state", HTMLElement);
var form = find("form", HTMLFormElement);
var password = find("#password", HTMLInputElement);
var button = find("#open", HTMLButtonElement);
var problem = find("#problem", HTMLElement);
var content = find("#content", HTMLElement);
var until = find("#until", HTMLElement);
function describe({ expires, limit, used }) {
	const left = limit > 0 ? `, ${countText(limit - used, "download", "downloads")} left` : "";
	until.textContent = `Until ${dateText(expires)}${left}`;
}
async function unlock(link, typed) {
	const room = await enter(link.secret, typed);
	const proof = () => proofOf(room, ticketFor(link.id));
	const received = await open(await transfer(link.id, proof()), proof(), room.identity);
	describe(received.transfer);
	content.replaceChildren(draw(received, proof, problem, describe));
	envelope.removeAttribute("data-closed");
	show(form, false);
}
function start() {
	const link = read(new URL(location.href));
	if (typeof link === "string") {
		problem.textContent = say(link);
		show(state, false);
		return;
	}
	form.addEventListener("submit", (event) => {
		event.preventDefault();
		button.disabled = true;
		problem.textContent = "";
		unlock(link, password.value).catch((error) => {
			const word = wordFor(error);
			problem.textContent = say(word);
			password.ariaInvalid = String(word === "wrong-password");
			password.focus();
		}).finally(() => {
			button.disabled = false;
		});
	});
	if (link.password) {
		show(state, false);
		show(form, true);
		password.focus();
		return;
	}
	unlock(link, "").catch((error) => {
		problem.textContent = say(wordFor(error));
	}).finally(() => show(state, false));
}
start();
addEventListener("hashchange", () => location.reload());
sweep().catch(() => void 0);
