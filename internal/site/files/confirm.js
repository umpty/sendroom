import { r as make } from "./dom.js";
// src/pages/confirm.ts
var patience = 5e3;
function confirming(label, name, act) {
	const button = make("button", {
		type: "button",
		className: "quiet",
		ariaLabel: name
	}, label);
	let timer;
	const calm = () => {
		clearTimeout(timer);
		timer = void 0;
		button.textContent = label;
		button.ariaLabel = name;
	};
	button.addEventListener("click", () => {
		if (timer !== void 0) {
			calm();
			act(button);
			return;
		}
		button.textContent = `${label}?`;
		button.ariaLabel = `${name}?`;
		timer = setTimeout(calm, patience);
	});
	button.addEventListener("blur", calm);
	return button;
}
export { confirming as t };
