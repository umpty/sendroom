/* empty css     */
import { t as account } from "./api.js";
import { n as linkField, o as countText, r as make, s as dateText, t as find } from "./dom.js";
import { n as write } from "./link.js";
import { t as Sender } from "./sender.js";
import { t as connect } from "./account.js";
// src/pages/send.ts
var keep = find("#keep", HTMLSelectElement);
var downloads = find("#downloads", HTMLSelectElement);
var password = find("#password", HTMLInputElement);
connect();
account().then(({ longest }) => {
	for (const option of [...keep.options]) if (Number(option.value) > longest) option.remove();
	if (keep.options.length === 0) keep.add(new Option("As long as possible", String(longest)));
}, () => void 0);
new Sender(async () => ({
	kind: "link",
	keep: Number(keep.value),
	downloads: Number(downloads.value),
	password: password.value
}), ({ id, secret, expires }, result) => {
	const locked = password.value !== "";
	const address = write(location.origin, {
		kind: "t",
		id,
		secret,
		password: locked
	});
	const limit = Number(downloads.value);
	const count = limit > 0 ? ` or ${countText(limit, "download", "downloads")}` : "";
	password.value = "";
	result.replaceChildren(linkField("Link", address), make("p", { className: "muted" }, `Until ${dateText(expires)}${count}${locked ? ", with password" : ""}`));
});
