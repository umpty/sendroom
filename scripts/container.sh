#!/bin/sh
set -eu

project=$(cd "$(dirname "$0")/.." && pwd)
architecture=$(docker version --format '{{.Server.Arch}}')
image=$project/image/linux/$architecture
work=$(mktemp -d)

cd "$project"
mkdir -p "$image"
CGO_ENABLED=0 GOOS=linux GOARCH=$architecture go build -o "$image/sendroom" ./cmd/sendroom
CGO_ENABLED=0 go build -o "$work/sendroom" ./cmd/sendroom
cp LICENSE "$image"
touch "$image/NOTICES"
docker build --quiet --tag ghcr.io/umpty/sendroom:latest . > /dev/null

awk '/^```yaml$/ { inside = 1; next } /^```$/ { inside = 0 } inside' README.md > "$work/compose.yaml"
cd "$work"
trap 'docker compose down --volumes 2> /dev/null; docker image rm ghcr.io/umpty/sendroom:latest > /dev/null; rm -rf "$work"' EXIT
docker compose up --detach --wait

sendroom() { HOME=$work/home XDG_CONFIG_HOME=$work/home XDG_STATE_HOME=$work/home ./sendroom "$@"; }
key=$(docker compose exec -T sendroom /usr/local/bin/sendroom key add anna)
printf '%s\n' "$key" | sendroom login http://127.0.0.1:8080
mkdir files got
head -c 50000000 /dev/urandom > files/film.bin
sendroom send files > link
docker compose restart
docker compose up --detach --wait
sendroom get --output got < link
cmp files/film.bin got/files/film.bin
docker compose logs --no-log-prefix
echo "the container works"
