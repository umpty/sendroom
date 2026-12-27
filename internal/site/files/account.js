import { h as signOut } from "./api.js";
import { t as find } from "./dom.js";
// src/pages/account.ts
function connect() {
	const leave = find("#leave", HTMLButtonElement);
	leave.addEventListener("click", () => {
		leave.disabled = true;
		signOut().then(() => location.assign("/"), () => {
			leave.disabled = false;
		});
	});
}
export { connect as t };
