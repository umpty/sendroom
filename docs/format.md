# Format

What is sent, and what the server gets to know about it. Version 1.

Nothing here is new cryptography. Files are [age](https://age-encryption.org/v1) files, made and opened by its own libraries: `filippo.io/age` in the program and `age-encryption` in the browser. Around them there is one key derivation with HKDF-SHA256 and scrypt.

## Links

```
https://send.example.org/t/<id>#k<secret>
```

| Path | For | After `#` |
|---|---|---|
| `/t/<id>` | Downloading a transfer | `k` and the secret, or `p` and the secret when a password is needed too |
| `/r/<id>` | Sending to a request | `k` and the secret |
| `/i/<id>` | Opening what was sent to a request | `k` and the secret |

- The id is 128 random bits and the secret 256, both in Base32 with small letters (`a` to `z` and `2` to `7`, no padding): 26 and 52 characters. Capitals are read too.
- A browser never sends what is after `#` to a server.
- Another letter before the secret means a newer format, and a program that does not know it says so.

## From a secret to keys

```
material = secret                                                          without a password
material = secret || scrypt(password, salt = "sendroom/v1/password" || secret, N = 131072, r = 8, p = 1, 32 bytes)

link     = HKDF-SHA256(secret,   salt = "", info = "sendroom/v1/link",     32 bytes)
access   = HKDF-SHA256(material, salt = "", info = "sendroom/v1/access",   32 bytes)
identity = HKDF-SHA256(material, salt = "", info = "sendroom/v1/identity", 32 bytes)
```

- `password` is UTF-8 in Unicode form NFC.
- `identity` is the private key of an age recipient with ML-KEM-768 and X25519, written as age does: Bech32 with the prefix `AGE-SECRET-KEY-PQ-`.
- `link` and `access` in Base32 are two proofs. The server has the SHA-256 of both and gives nothing to somebody without them, also not the sealed bytes. A receiver always shows both, with a dot between them. They say nothing about each other or about `identity`.
- `link` only shows that somebody has the link. With it the server knows who may try a password, so whoever does not have the link cannot use up the tries. Both proofs are there without a password too, and look the same.
- The proof of a request (`/r/`) and of an inbox (`/i/`) is `access` alone. They have no password.

So the password is needed for the key itself. The server is never told whether there is one. It finds out when somebody types a wrong one, because only then the first proof is right and the second is not. In a page it can also guess it from the time that passes until the page asks for the files. Somebody who has the link and not the password can only guess by asking the server, which [limits that](architecture.md#shares). Somebody who has the link and also controls the server can try 131072 rounds of scrypt per guess on machines of his own, so a password has to be good in that case.

`internal/format/testdata/rooms.json` has examples.

## A transfer

One sequence of bytes, of which the server knows two lengths:

```
sealed list of files || sealed content
```

**The list** is an age file for the identity of the link. Inside is JSON, followed by spaces up to 64 KiB, 256 KiB, 1 MiB or 4 MiB:

```json
{
  "version": 1,
  "created": "2026-03-04T05:06:07Z",
  "identity": "AGE-SECRET-KEY-PQ-1...",
  "files": [{ "path": "photos/a.jpg", "size": 1234, "modified": "2026-01-02T03:04:05Z" }]
}
```

- `path` has slashes between directories. It is refused when it is empty, absolute, over 1024 bytes, begins with `.sendroom-` in any case, or holds `.`, `..`, a backslash, a control character or bytes that are no UTF-8. Every path is there once. A transfer has at most 10,000 files.
- `identity` is a fresh key for the content. So nobody can put another content behind the list.

**The content** is an age file for that identity: all files one after the other in the order of the list, followed by zeros up to a [Padme](https://petsymposium.org/popets/2019/popets-2019-0056.php) length, and at least 64 KiB. Padme keeps about as many bits of a length as the length of the length has. It adds at most 12 percent, and at most 3 percent above a gigabyte.

age seals 64 KiB at a time with ChaCha20-Poly1305 in the STREAM construction. Each chunk has its number in the nonce, and the last one a mark. A chunk that is changed, swapped, repeated, missing or from another file does not open, and a file that was cut short has no last chunk. One file out of many is opened by its chunks alone.

A receiver compares the length of the content with what the list says, before it opens anything.

## A request

Whoever asks for files makes two secrets. One is in the link to send (`/r/`), the other in the link to the inbox (`/i/`).

The server stores a card: an age file for the identity of the first secret, with JSON padded to 4 KiB:

```json
{ "version": 1, "recipient": "age1pq1...", "title": "Photos of the trip" }
```

`recipient` is the public key that belongs to the second secret. A sender opens the card with his link and seals the list of files for that recipient. Then only the inbox can open it, and not another sender. The content is made as above.

The server knows neither of the two public keys, so it cannot make a card or a transfer that opens.

## Going on

An upload that is cut goes on at the byte where the server is. The sealed bytes that may have left already have to be the same again, because sealing two texts with one key and one number would give both away. The program in a terminal writes down the SHA-256 of every 16 MiB before a byte of them leaves. After a restart it reads the files from the start and compares. When something is different it gives up the upload and never uses the key again. A page keeps the sealed bytes in memory until they arrived, and starts with a new key after a reload.

## Without sendroom

The bytes can be opened with the [age](https://github.com/FiloSottile/age) command, version 1.3 or newer, and the identity from the derivation above: first the list, then the content with the identity in the list. `make extra` does this with [rage](https://github.com/str4d/rage), which is another implementation.

## What the server learns

| The server learns | It does not learn |
|---|---|
| The padded size, and whether the list is longer than about 500 files | The size, the number, the names, the types and the dates of the files |
| When a transfer was sent, with which key, how long and how often it can be downloaded | What a key sent. The list of transfers has no names for that reason |
| The network addresses of senders and receivers, and when they come | The link and the password. Whether there is one shows when somebody types a wrong one |
| Which part of the content somebody reads. Whoever takes one file out of several shows about where it is and how large it is | Which file that is |
| How large and how many the uploads to a request can be, and which transfers belong to it | The title of the request, and who sent something |

## What this protects against, and what not

| Somebody | Can | Cannot |
|---|---|---|
| Reads the disk or a backup of the server | See the left column above | Open anything, download anything, or sign in: there are only hashes of proofs and keys |
| Runs the server, or broke into it | Delete, withhold, keep a copy after it expired, show an old transfer in an inbox again | Open or change a transfer, or make one that opens |
| Reads the network | See nothing, with HTTPS | |
| Has the link | Download, as long as there are downloads left. Everybody with the link can | Open it without the password, change it, delete it |
| Has the link of a request | Send to it, up to its limits, under any name | See what others sent |

**A page is only as honest as its server.** The browser runs what the server sends at that moment. A server that was taken over can send a page that gives away the link, and nobody would see it. All encryption in web pages has this limit, whatever they say. The program in a terminal does not have it: it comes from a release with a checksum and an attestation, and never runs anything a server sends. When the server itself is in doubt, both sides use `sendroom send` and `sendroom get`.

Nobody signs anything: whoever receives something knows that it came from somebody with the link, not from whom.
