# Brief

| Field | Value |
|---|---|
| Size | application |
| Blueprint | [service.md](https://github.com/umpty/handbook/blob/main/blueprints/service.md), [web-app.md](https://github.com/umpty/handbook/blob/main/blueprints/web-app.md) and [cli.md](https://github.com/umpty/handbook/blob/main/blueprints/cli.md) |
| Stack | go, with `web` for the pages |
| Owner | ssl |

## Problem

A file that is too large for mail goes to a service of somebody else, which can read it. The ones to host yourself fall into two groups. Those that go on after a broken connection store the files in the clear. Those that encrypt in the browser start all over when the connection breaks for some seconds, which makes files of many gigabytes a matter of luck on a phone or a train. And asking somebody without an account for files usually means giving up encryption.

## Users

People who send large files to others now and then, such as recordings, photos, scans and backups: a family, a small office, a freelancer with customers. One of them can start a binary or a container and put a reverse proxy in front. The others get a link and know nothing about it.

## Prior art

The tools that were used ran in containers. A file of 200 MB was sent with Chromium through a proxy that cut all connections after five seconds and let them through again six seconds later.

| Tool | Used or read | Gets right | Gets wrong | We take |
|---|---|---|---|---|
| Send, the fork of Firefox Send by timvisee | Used | Encrypts in the browser, the key is in the link. Expires by date and by number of downloads | The cut ended the upload with "Something went wrong". Needs Redis. Anybody who reaches the page can upload. On Safari and on Firefox for phones a download is collected in memory. No requests | The key behind `#`, both ways to expire |
| SkySend 3.6 | Used, and its documentation read | The most complete one: encrypts files, notes and requests, a command, a good study of what each browser can save | The cut ended the upload with "Failed", and its interface has no way to go on with a download. By default anybody can upload. The server learns the exact size and the number of files. A format of its own that no other program opens. AGPL | What it found out about Safari |
| PsiTransfer 2 | Used | Went on after the cut and finished | Files are stored in the clear, only the list can have a password. Anybody can upload by default | Going on at the byte where the server is |
| transfer.sh | Used | One binary, works with curl, downloads go on | An upload that was cut starts again. Encryption is done by the server | The link on the standard output |
| Gokapi | Started, documentation read | One binary, only users with an account upload, requests | Its manual says that requests bypass the encryption between the ends, and that Firefox may truncate encrypted downloads. The size of a chunk is held in memory. AGPL | Keys for those who may upload |
| croc | Read | The best command for two people at two terminals. Goes on after a break | Both have to be there at the same time, and both need the program | Secrets are never arguments |
| FilePizza | Read | Nothing is stored anywhere | The page of the sender has to stay open until the receiver is done, one after the other | |

## What makes this one worth using

1. **It encrypts and it goes on.** Uploads and downloads survive broken connections, a server that restarts and, in the command, being killed. No other tool in the table has both.
2. **The files are age files.** The format is published, reviewed and has several implementations. Whoever has the link can open them without sendroom.
3. **Requests are encrypted too**, for the inbox alone. Another sender with the same link cannot open them, and neither can the server.
4. **The server learns little and says what.** Not the number of files, their names, their exact size or whether there is a password. [The list](format.md#what-the-server-learns) is part of the documentation.
5. It is one binary without a database, and nobody without a key or a request can put anything on it.

## Stack

Go: a network service and a command that ship as one binary, and the reference implementation of age is a Go library by its author ([stack.md](https://github.com/umpty/handbook/blob/main/stack.md), steps 2 and 3). The pages are TypeScript, because the same author maintains an implementation of age for browsers. Rust was ruled out because nothing here is bound by latency or by parsing at speed. The server has no database: a transfer is a file with a small state next to it, everything expires, and SQLite would add 5 MB to the program for nothing that is needed.

## Scope

- Sending files and directories, from a page and with a command. Links that expire by date and by number of downloads, with an optional password.
- Receiving, from a page and with a command, one file or all of them.
- Requests: a link with which somebody without a key sends files, and one for the inbox.
- Going on after a break, in both directions.
- Keys for those who may send, a list of what they sent, deleting it.

## Non goals

- Accounts with mail addresses and passwords, roles, single sign on.
- Previews, comments, versions, a permanent store. It is not a drive.
- S3 and other remote storage.
- Files that go from one browser to another without a server.
- TLS certificates. A reverse proxy does that.
- Mail. Whoever sends a link does it the way he likes.

## Updates

The installer, Homebrew or the container image, from the table in [updates.md](https://github.com/umpty/handbook/blob/main/updates.md). The data directory records the version of its format. A newer one is refused. Links say which version they are, and a program that does not know it says so.

## Budgets

Measured on a Linux worker of GitHub with 4 processors, server and command on the same machine. All files are in memory (`/dev/shm`), because the disk of a worker takes only about 150 MB a second.

| Budget | Target | Measured by |
|---|---|---|
| Sending 2 GB with the command | at least 200 MB a second | `make extra` |
| Receiving 2 GB with the command | at least 200 MB a second | `make extra` |
| Resident memory of the server with 50 uploads and 50 downloads at once | under 100 MB | `make extra` |
| Resident memory of the command while it sends 2 GB | under 120 MB | `make extra` |
| Start with 10,000 transfers until ready | under 1 s | `make extra` |
| Start of the command, `--version` | under 50 ms | `make extra` |

## Entry points

In [architecture.md](architecture.md#threats).

## Deviations

- **No migrations and no database.** The state of a transfer is a small file that is replaced in one step. The version of the directory is checked at the start.
- **No idempotency key.** Everything is made with a name that the client chose, so the same call twice does the same as once.
- **No metrics endpoint and no trace context.** One small server. `/readyz` says when it is full, and the log says what it deleted.
- **No manual page.** The help of each command is complete.
- **A link is not accepted as an argument.** Others on the machine could read it. That costs one line more.

## Done

- A transfer of 200 MB survives connections that break every few seconds, `kill -9` of the server and `kill -9` of the command, in both directions, and is the same afterwards.
- A changed, swapped, missing or repeated piece is noticed, and no file gets its name.
- The files open with another implementation of age.
- With a full disk nothing is accepted that does not fit, and what is there stays.
- 1500 unfinished connections a second do not stop somebody who has a key or a link, also through nginx as in the README. Through Caddy it is 500.
- Every page works in WebKit, Firefox and Chromium at 390, 1024 and 1440 px, light and dark, with the keyboard, with no finding of the accessibility check.
- What each browser can save, and up to which size, is measured in the real ones and [written down](browsers.md).
