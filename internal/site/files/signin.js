/* empty css     */
import { m as signIn, w as wordFor } from "./api.js";
import { c as say, t as find } from "./dom.js";
// src/pages/signin.ts
var form = find("form", HTMLFormElement);
var key = find("#key", HTMLInputElement);
var problem = find("#problem", HTMLElement);
var button = find("button", HTMLButtonElement);
form.addEventListener("submit", (event) => {
	event.preventDefault();
	button.disabled = true;
	signIn(key.value.trim()).then(() => location.reload(), (error) => {
		const word = wordFor(error);
		problem.textContent = say(word === "denied" ? "key" : word);
		key.ariaInvalid = "true";
		key.focus();
		button.disabled = false;
	});
});
