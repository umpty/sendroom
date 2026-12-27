# Contributing

This project follows the [umpty handbook](https://github.com/umpty/handbook). Read `process.md` there before the first change.

```sh
make check
```

runs the lint, tests and audit of CI. `make fmt` formats. A change is ready when `make check` passes.

## Requirements

- [Go](https://go.dev/dl/); the toolchain is pinned in `.go-version` and `make` fetches it
- make and `jq`
- A C compiler, which the race detector needs on Linux and Windows
- [Node](https://nodejs.org), the version in `web/.node-version`, for the pages
- `make setup` installs the remaining tools into `.tools`

## More tests

`make extra` needs Linux, Docker and some gigabytes of memory. It kills the program many times, measures the budgets, opens files with another implementation of age, and lets strangers attack a server behind Caddy and nginx. `extra.yml` runs it on GitHub.

`scripts/container.sh` builds the image and follows the README with it.

## The pages

`web/` is a second stack with a `Makefile` of its own, made from `template-web`. It builds into `internal/site/files`, and that result is committed, so the program builds with Go alone. After a change run `make -C web build` and commit both. The check of the pages fails when they do not belong together.

An update of a package for the pages also needs `make -C web build` and a commit on its branch.

## Deviations

- `ci.yml`, `release.yml` and `.github/dependabot.yml` are not managed, because they also check and update the pages. `web.yml` is a copy of the shared one that does not publish them as a site.
- `.github/shipped.sh` is not managed, because `NOTICES` also has the licenses of what is in the pages.
- The scripts of the pages are not minified, so that everybody can read what runs in his browser. The limit on their size, `BUDGET`, is 180 KB for all pages together for that reason. More than half of it is the encryption, twice, because a service worker has to be one file.
- In `web/`, the coverage leaves out `src/pages`, the workers, `sender.ts`, `received.ts` and `ways.ts`: they only connect the page and the browser to the rest. The tests in three browsers in `test/e2e` run them against the real program.
- The tests in `cmd/sendroom` import no package of the program. Go would not count what the built program covers.
