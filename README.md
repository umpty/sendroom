<img src=".github/logo.svg" width="72" height="72" alt="">

# sendroom

Self hosted sending and receiving of large files, encrypted before they leave the sender, with uploads and downloads that resume.

## Install and update

The server as a container, with this `compose.yaml`:

```yaml
services:
  sendroom:
    image: ghcr.io/umpty/sendroom:latest
    ports:
      - "127.0.0.1:8080:8080"
    volumes:
      - data:/home/nonroot
    read_only: true
    cap_drop: [ALL]
    security_opt: [no-new-privileges:true]
    restart: unless-stopped
    healthcheck:
      test: [CMD, /usr/local/bin/sendroom, health]
      interval: 30s
      start_interval: 1s
      start_period: 30s
volumes:
  data:
```

```sh
docker compose up --detach
docker compose exec sendroom /usr/local/bin/sendroom key add anna
docker compose pull && docker compose up --detach
```

The second line makes a key for somebody who may send. The last one updates.

The server and the command are the same program, and it is one file. On Linux and macOS:

```sh
curl -fsSL https://raw.githubusercontent.com/umpty/install/main/install.sh | sh -s -- sendroom
```

On Windows:

```powershell
& ([scriptblock]::Create((irm https://raw.githubusercontent.com/umpty/install/main/install.ps1))) -Name sendroom
```

Run the same command again to update. With Homebrew: `brew install umpty/tap/sendroom` and `brew upgrade`.

## Usage

On the server:

```sh
sendroom serve
```

In another terminal, make a key for everybody who may send:

```sh
sendroom key add anna
```

Anna opens `http://127.0.0.1:8080`, signs in with the key that this printed, chooses files and gets a link. Whoever opens the link saves the files, one by one or all of them as an archive. Neither of them needs anything but a browser. Files of 5 GB went through Chrome, Firefox and Safari without filling the memory. [What was measured](docs/browsers.md). An upload in a browser goes on after a break as long as its page stays open, and a reload starts it again. A reload also starts a download again, but in the same tab it does not count twice.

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
- With `--downloads 1` the only download can be taken up again for an hour after its last byte, by the same command or in the same tab. After that the file is gone. On a full disk a new download with a limited number cannot start, because it cannot be counted.
- `sendroom help <command>` describes every option, the JSON output and the exit codes.

### Ask somebody for files

```sh
sendroom request --title 'Photos of the trip' --expires 14d
```

Or on the page `Requests`. That gives two links. Give the first one away: its holder sends you files without a key, in a browser or with `sendroom send --to-request`. The second one opens them, in a browser or with `sendroom get`. Keep it, because nobody can make it again.

### What is encrypted

The files are sealed on the machine of the sender, as [age](https://age-encryption.org) files, and opened on that of the receiver. The key is the part of the link after `#`, which never goes to the server.

- The server learns a rounded size, times and network addresses. It does not learn the names, the number or the exact size of the files, or whether there is a password until somebody types a wrong one. [The whole list](docs/format.md#what-the-server-learns).
- Everybody with the link can download. The password helps when the link gets into the wrong hands. Whoever has the link but not the password can still keep others from starting a download, by typing wrong ones all the time.
- In a browser you trust the server with one more thing: the page itself. A server that was taken over could send a page that passes the key on. The command does not have this problem, because it does not come from the server.
- Files are out of reach at the second they expire, and deleted from the disk within half a minute.

## On the internet

Put a reverse proxy with a certificate in front. Signing in and the pages need HTTPS everywhere but on the machine itself. A complete `Caddyfile`:

```
{
	servers {
		timeouts {
			read_header 10s
			read_body 10s
		}
	}
}

files.example.com {
	reverse_proxy 127.0.0.1:8080 {
		transport http {
			keepalive_idle_conns_per_host 1000
		}
	}
}
```

For nginx, in the `server` block:

```nginx
client_header_timeout 10s;
client_max_body_size 20m;

location / {
	proxy_pass http://127.0.0.1:8080;
	proxy_http_version 1.1;
	proxy_set_header Connection "";
	proxy_set_header Host $host;
	proxy_set_header X-Forwarded-For $remote_addr;
	proxy_set_header X-Forwarded-Proto $scheme;
	proxy_request_buffering off;
	proxy_buffering off;
}
```

- `Host` is needed to sign in in a browser. Write `$host:$server_port` when the public address has a port. `X-Forwarded-For` tells visitors apart, which counts for the limits of each.
- nginx is installed with room for so few connections that strangers can take all of them. Write `worker_rlimit_nofile 65535;` at the top of `nginx.conf`, and `worker_connections 32000;` in `events`.
- An upload is a series of requests of 16 MB at most, and of less when the connection is slow or the proxy takes no more.
- The limits in time are for strangers who begin requests and never end them. With 1500 of those a second through nginx, or 500 through Caddy, others can still sign in, send and receive, on a machine with 4 processors. Caddy takes 1 GB of memory then, and 1500 a second are too many for it.

## Configuration

Every option of `sendroom serve` is also a variable. An option wins.

| Variable | Option | Default | |
|---|---|---|---|
| `SENDROOM_LISTEN` | `--listen` | `127.0.0.1:8080` | Address and port |
| `SENDROOM_DATA` | `--data` | `~/.local/share/sendroom` | Directory of the data. On macOS `~/Library/Application Support/sendroom`, on Windows `%LOCALAPPDATA%\sendroom` |
| `SENDROOM_MAX_EXPIRY` | `--max-expiry` | `30d` | Longest time that files can be kept |
| `SENDROOM_MAX_STORAGE` | `--max-storage` | `0` | Most room for all files together, 0 for no limit but the disk |
| `SENDROOM_MIN_FREE` | `--min-free` | `1G` | Take no files when the disk would have less free than this |
| `SENDROOM_KEY_SHARE` | `--key-share` | `50` | Most of all room that the files of one key can take, in percent, when there is more than one key |

Room is taken when an upload begins, for all of it, and comes back a day after its last byte when it stops. So two keys together can keep all others out until then. Give keys to people you trust, and take one away with `sendroom key remove`. Its requests take nothing any more, what it sent stays until it expires.

To back up or move a server, stop it and copy the directory of the data. Everything is in there.

The command reads `SENDROOM_SERVER` and `SENDROOM_KEY` instead of what `sendroom login` stored.

## Development

```sh
make check
```

See [CONTRIBUTING.md](CONTRIBUTING.md).

## License

[MIT](LICENSE)
