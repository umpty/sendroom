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

## Usage

```sh
sendroom
```

## Development

```sh
make check
```

See [CONTRIBUTING.md](CONTRIBUTING.md).

## License

[MIT](LICENSE)
