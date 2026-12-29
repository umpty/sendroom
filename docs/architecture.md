# Architecture

## Context

One program that is the server and the command. The server is one process with one directory. It talks to:

- Senders, who have a key, or the link of a request.
- Receivers, who have a link.
- A reverse proxy in front of it, which does TLS.

The command talks to the server, and to the files of its user.

## Components

| Component | Responsible for | May depend on |
|---|---|---|
| `internal/format` | Links, keys, sealing, the list of files. [format.md](format.md) | |
| `internal/disk` | Writing a file in one step, locks, free space | |
| `internal/vault` | The directory: transfers, requests, keys, sessions, room, deleting what is over | `disk` |
| `internal/share` | Dividing places | |
| `internal/door` | Limiting connections | |
| `internal/visitor` | Telling visitors apart, and what each can spend | |
| `internal/api` | HTTP: who asks, limits, answers. [openapi.json](openapi.json) | `vault`, `share`, `door`, `visitor`, `format` for names |
| `internal/site` | The pages, as they were built, with their headers | |
| `internal/server` | Settings, wiring, start and stop | `api`, `site`, `vault`, `door` |
| `internal/client` | Sending and receiving, going on after a break | `format`, `disk`, the messages of `api` |
| `internal/visible`, `internal/console` | Text on a terminal | |
| `cmd/sendroom` | Commands and exit codes | all of them |

The server never opens anything: `vault` and `api` have no key.

The pages are in `web/`, with the same split:

| Part | Responsible for |
|---|---|
| `link`, `list`, `size`, `encoding` | The format, a second time. Both sides are tested with the same vectors in `internal/format/testdata` |
| `content`, `zip`, `job` | Opening pieces, and putting files into an archive while they arrive |
| `api`, `problem` | Asking the server, trying again, one word for each thing that can go wrong |
| `upload.worker` | Sealing and sending, away from the page |
| `download.worker`, `disk.worker` | Saving, see [below](#saving-in-a-browser) |
| `pages/`, `sender`, `received`, `dom` | What is on the screen |

## Concurrency

Goroutines with an owner that waits for them. A mutex guards the maps of transfers and requests, and one mutex each the state of a transfer. The first is always taken before the second. No bytes of a body are read or written while one is held. A transfer has one writer. A newer connection of the same upload ends the older one and waits until it is done.

## Data

Everything is in the data directory, which only its owner can read.

| File | Holds |
|---|---|
| `format` | The version of this format |
| `transfers/<id>/content` | The sealed bytes |
| `transfers/<id>/state.json` | Sizes, how much arrived, times, limits, hashes of proofs, downloads that are under way |
| `requests/<id>.json` | Limits, hashes of proofs, the sealed card |
| `keys.json` | Name and hash of each key |
| `sessions.json` | Hashes of the sessions of browsers |

A state is written to a new file, flushed and renamed. An answer that says that bytes arrived is given after the disk has them and the state says so. A newer format is refused and left as it is.

## Flows

### Sending

1. The sender makes the secrets, seals the list of files, and announces both sizes. The server takes the room for it, or says that there is none. Nothing was sent until here.
2. The sealed bytes go up in requests of 64 KiB to 16 MiB, each at an offset. A quick connection sends more at a time, so that each takes some seconds at most, because a proxy may limit the time of a request. What arrives before a connection breaks stays. The command sends frames of 16 KiB over HTTP/2, because a proxy passes nothing of a frame on before it has all of it. Then the sender asks where the server is, and goes on from there.
3. With the last byte the time starts to run.

A transfer that is not complete is deleted 24 hours after its last byte.

### Receiving

1. The receiver shows the proof and reads the sealed list. That does not count.
2. It chooses a random ticket, writes it down, and shows its hash. That counts as one download. The same hash again does not count again, so a lost answer costs nothing.
3. With the ticket it reads the content, any part of it and as often as needed. A page keeps the ticket for its tab, so opening it again goes on with the same download. A download ends when the receiver says so, or an hour after its last byte. After the last one the transfer is deleted.

### Saving in a browser

No page can write a file where the user wants it, in all browsers. There are three ways, and the page takes the first one that works:

1. **As a stream.** A service worker for `/download/` answers a request for the file with the opened bytes, while they arrive. The browser saves it as any other download. Not in browsers of Apple, which collect such an answer and never save it.
2. **Over the disk.** A worker writes the opened bytes to the private storage of the page, and the page hands that file to the browser. It needs room for the file twice. The copy is deleted after a quarter of an hour, because nobody tells the page when the browser is done, or when somebody opens a page an hour later or more.
3. **In memory**, up to 256 MB.

Otherwise the page says that the file is too large for this browser, and shows the command. [browsers.md](browsers.md) says how each browser saves.

### Deleting

A transfer that is over is refused from that moment on, and deleted from the disk within 30 seconds. A download that is under way ends. The state goes first, so nothing brings the transfer back when the server is killed in between. When the disk refuses, that is in the log and tried again. All of this works on a full disk: signing in and deleting do not wait for something to be written. Deleting a file does not wipe the blocks of the disk, and does not reach into backups. What stays there is sealed, and its key was never on the server.

## Answers

Every refusal is `application/problem+json` with one of these types:

| Type | Status | Means |
|---|---|---|
| `urn:sendroom:invalid` | 400, 411 | The request is wrong |
| `urn:sendroom:sign-in` | 401 | A key is needed |
| `urn:sendroom:denied` | 403 | The proof is wrong |
| `urn:sendroom:wrong-password` | 403 | The proof of the link is right, that of the password is not |
| `urn:sendroom:foreign-site` | 403 | Another site made the browser ask |
| `urn:sendroom:insecure` | 403 | Signing in needs HTTPS |
| `urn:sendroom:gone` | 404 | It is not there, or not any more |
| `urn:sendroom:too-slow` | 408 | The body did not arrive |
| `urn:sendroom:offset` | 409 | The upload is at `received` |
| `urn:sendroom:not-complete` | 409 | The upload is not complete |
| `urn:sendroom:taken` | 409 | The name belongs to something else |
| `urn:sendroom:used-up`, `urn:sendroom:closed` | 410 | No downloads left, or the request takes no more |
| `urn:sendroom:too-large`, `urn:sendroom:request-full` | 413 | Over a limit |
| `urn:sendroom:busy`, `urn:sendroom:too-many-tries` | 429 | Try again after `Retry-After` |
| `urn:sendroom:failure` | 500 | The log of the server says why |
| `urn:sendroom:no-room` | 507 | The disk or the storage is full |
| `urn:sendroom:key-full` | 507 | The key has its part of the room |

## Threats

What the sealed bytes protect against is in [format.md](format.md#what-this-protects-against-and-what-not). This is about the server.

| Asset | Entry point | Trust boundary | Threat | Defence |
|---|---|---|---|---|
| Room on the disk | `PUT /transfers`, `PUT /requests/.../transfers` | Internet | Using the server as free storage | Only a key, or the link of a request that somebody with a key made, within its limits |
| Room on the disk | The same | Key to server | Filling the disk | All of the room is taken before the first byte, with what other uploads still need. A part of the disk stays free. What is not finished goes after a day. With more than one key, one takes at most half of the room, or what `--key-share` says |
| Transfers | Paths and proofs | Internet | Guessing | Ids of 128 bits, proofs of 256. Only hashes are stored, and compared in constant time |
| A password | The proof to read | Whoever has the link | Trying passwords | 10 wrong ones in 10 minutes for each visitor, 100 a day for each transfer, which only somebody with the link can use up. A page or a program needs 128 MB of memory for each |
| The server | All paths | Internet | Holding every connection, memory or place | [Shares](#shares) |
| Files of the user | Names in the list of files | Sender to receiver | A name that leads out of the directory, replaces a file or deceives the eye | Names are checked by the format and again by the system, files are written below an open directory (`os.Root`), nothing is written over, characters that cannot be seen are shown as escapes |
| Files of the user | `sendroom get` | Server to receiver | Content that is not what was sent | No file has its name before all of them are complete and opened |
| The session | The pages | Other sites | Requests that another site starts | `SameSite=Strict`, `Sec-Fetch-Site` and `Origin` are checked, `__Host-` cookie that scripts cannot read |
| Links and keys | Process list, shell history, logs | Other users of the machine | Reading them | Links, keys and passwords are never arguments: they are typed, piped or in the environment. Logs hold ids only, and an id opens nothing |

Out of scope: somebody who can read the files of the user who runs the command, because an unfinished upload has to go on without a question; a firewall in front of the server; and hiding who talks to the server.

## Shares

Nothing that is shared is taken by a request before it is known who it belongs to. Every request but signing in shows who it is in its head, and the body of signing in is a few hundred bytes.

| Shared | All of it | What a stranger can take | What is kept apart |
|---|---|---|---|
| Connections | 2000 | Any, until somebody needs one: then one goes that nobody claimed, of the address that has the most of them, the oldest | Claimed ones, at most 1500: 500 by uploads, 750 by downloads, 250 by other requests with a key. So at least 500 can be given away |
| Uploads at once | 350 with a key, 150 to requests | None. Somebody with the link of a request gets 50 of the 150 | 100 for each key |
| Downloads at once | 750 | None. Somebody with a link gets 50 for that transfer | |
| Memory | 256 KB for an upload, 32 KB for a download | A head of up to 16 KB for each connection | |
| Time | | 10 seconds for a head, 10 for a small body | An upload or a download may take as long as it needs, while something moves within 60 seconds |
| Wrong passwords | 100 a day for each transfer | None. Somebody with the link gets 10 in 10 minutes, and so all 100 in an hour and a half | Downloads that have begun go on, also after a break |
| Room | The disk | None. Somebody with the link of a request gets what the request allows, out of the part of the key that made it | Half of it for the other keys |

A visitor is an IPv4 address or an IPv6 network of 64 bits, as the proxy reports it. Wider networks of IPv6 count together: 56 bits for two visitors, 48 bits for four. Without a proxy that reports it, everybody behind the proxy is one visitor.

This stays with whoever has a link but not its password: he can use up the wrong passwords, from one address in an hour and a half. After that one comes back every 15 minutes, and he can take each of them too. So nobody else begins a download for as long as he goes on, up to the end of the transfer. Send it again with a new link then. Without that limit a short password could be found.

This stays with strangers:

- New connections in such numbers that 500 of them come before a request is complete, which is 5,000 a second when the sender is 100 ms away. That needs a firewall in front.

`cmd/sendroom/strangers_linux_test.go` begins 1500 connections a second in five ways, and signs in, sends and receives beside them. `scripts/proxies.sh` does the same through nginx, and with 500 a second through Caddy, with the settings of the README.

## Constraints

Linux, macOS and Windows, on x86-64 and ARM64. The budgets are in [brief.md](brief.md#budgets).
