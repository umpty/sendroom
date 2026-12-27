import { account } from '../api.ts';
import { find, linkField, make } from '../dom.ts';
import { write } from '../link.ts';
import { Sender } from '../sender.ts';
import { countText, dateText } from '../texts.ts';
import { connect } from './account.ts';

const keep = find('#keep', HTMLSelectElement);
const downloads = find('#downloads', HTMLSelectElement);
const password = find('#password', HTMLInputElement);

connect();

account().then(
  ({ longest }) => {
    for (const option of [...keep.options]) {
      if (Number(option.value) > longest) {
        option.remove();
      }
    }
    if (keep.options.length === 0) {
      keep.add(new Option('As long as possible', String(longest)));
    }
  },
  () => undefined,
);

new Sender(
  async () => ({
    kind: 'link',
    keep: Number(keep.value),
    downloads: Number(downloads.value),
    password: password.value,
  }),
  ({ id, secret, expires }, result) => {
    const locked = password.value !== '';
    const address = write(location.origin, { kind: 't', id, secret, password: locked });
    const limit = Number(downloads.value);
    const count = limit > 0 ? ` or ${countText(limit, 'download', 'downloads')}` : '';
    password.value = '';
    result.replaceChildren(
      linkField('Link', address),
      make(
        'p',
        { className: 'muted' },
        `Until ${dateText(expires)}${count}${locked ? ', with password' : ''}`,
      ),
    );
  },
);
