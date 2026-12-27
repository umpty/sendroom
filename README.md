<img src=".github/logo.svg" width="72" height="72" alt="">

# sendroom

Self hosted sending and receiving of large files, encrypted before they leave the sender, with uploads and downloads that resume.

Not released yet.

## Install and update

Linux and macOS:

```sh
curl -fsSL https://raw.githubusercontent.com/umpty/install/main/install.sh | sh -s -- sendroom
```

Windows:

```powershell
& ([scriptblock]::Create((irm https://raw.githubusercontent.com/umpty/install/main/install.ps1))) -Name sendroom
```

Run the same command again to update. With Homebrew: `brew install umpty/tap/sendroom` and `brew upgrade`.

The server and the command are the same program.

## Usage

On the server:

```sh
sendroom serve
```

In another terminal, make a key for everybody who may send:

```sh
sendroom key add anna
```

Anna opens `http://127.0.0.1:8080`, signs in with the key that this printed, chooses files and gets a link. Whoever opens the link saves the files, one by one or all of them as an archive. Neither of them needs anything but a browser.

### On the command line

On the machine of Anna:

```sh
sendroom login http://127.0.0.1:8080
sendroom send film.mkv photos/
```

```
Sent 212 files, there until 2026-03-11 14:02
http://127.0.0.1:8080/t/b4sqnx6u3lf2sdh6qcgvt25dla#kui3hcgzb5ofx4fiyvmuckdihjonlw5vh5zbih6h5cvymovqz4jpq
```

Whoever gets the link runs this and pastes it:

```sh
sendroom get
```

More:

```sh
sendroom send --expires 2d --downloads 1 --password report.pdf
sendroom get --list
sendroom get --output ~/Downloads < link.txt
sendroom list
sendroom delete b4sqnx6u3lf2sdh6qcgvt25dla
```

- An upload or a download that was stopped goes on where it was when the same command runs again. A connection that breaks is tried again for 15 minutes.
- Links, keys and passwords are never arguments, because others on the machine can read those. They are asked for, read from the standard input, or taken from `SENDROOM_LINK`, `SENDROOM_KEY` and `SENDROOM_PASSWORD`.
- `sendroom help <command>` describes every option, the JSON output and the exit codes.

### Ask somebody for files

```sh
sendroom request --title 'Photos of the trip' --expires 14d
```

Or on the page `Requests`. That gives two links. Give the first one away: its holder sends you files without a key, in a browser or with `sendroom send --to-request`. The second one opens them, in a browser or with `sendroom get`. Keep it, because nobody can make it again.

### What is encrypted

The files are sealed on the machine of the sender, as [age](https://age-encryption.org) files, and opened on that of the receiver. The key is the part of the link after `#`, which never goes to the server.

- The server learns a rounded size, times and network addresses. It does not learn the names, the number or the exact size of the files, or whether there is a password. [The whole list](docs/format.md#what-the-server-learns).
- Everybody with the link can download. The password helps when the link gets into the wrong hands.
- In a browser you trust the server with one more thing: the page itself. A server that was taken over could send a page that passes the key on. The command does not have this problem, because it does not come from the server.
- Files are out of reach at the second they expire, and deleted from the disk within half a minute.

## Configuration

Every option of `sendroom serve` is also a variable. An option wins.

| Variable | Option | Default | |
|---|---|---|---|
| `SENDROOM_LISTEN` | `--listen` | `127.0.0.1:8080` | Address and port |
| `SENDROOM_DATA` | `--data` | `~/.local/share/sendroom` | Directory of the data. On macOS `~/Library/Application Support/sendroom`, on Windows `%LOCALAPPDATA%\sendroom` |
| `SENDROOM_MAX_EXPIRY` | `--max-expiry` | `30d` | Longest time that files can be kept |
| `SENDROOM_MAX_STORAGE` | `--max-storage` | `0` | Most room for all files together, 0 for no limit but the disk |
| `SENDROOM_MIN_FREE` | `--min-free` | `1G` | Take no files when the disk would have less free than this |

The command reads `SENDROOM_SERVER` and `SENDROOM_KEY` instead of what `sendroom login` stored.

## Development

```sh
make check
```

See [CONTRIBUTING.md](CONTRIBUTING.md).

## License

[MIT](LICENSE)
