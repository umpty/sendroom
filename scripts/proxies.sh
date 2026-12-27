#!/bin/sh
set -eu

project=$(cd "$(dirname "$0")/.." && pwd)
work=$project/dist/proxies
image=sendroom-proxies

mkdir -p "$work/cmd/sendroom"
cd "$project"
CGO_ENABLED=0 GOOS=linux go build -o "$work/sendroom" ./cmd/sendroom
CGO_ENABLED=0 GOOS=linux go test -c -o "$work/attack" ./cmd/sendroom
cp README.md "$work"
docker build --quiet --tag "$image" --file scripts/proxies.Dockerfile scripts > /dev/null
trap 'docker image rm "$image" > /dev/null' EXIT
docker run --rm --init --cpus "${CPUS:-2}" --memory "${MEMORY:-2g}" --ulimit nofile=200000 --tmpfs /tmp:exec,mode=1777 \
	--volume "$work:/work:ro" --workdir /work/cmd/sendroom --entrypoint /work/attack \
	--env SENDROOM_TEST_PROGRAM=/work/sendroom --env SENDROOM_PROXIES=1 --env HOME=/tmp \
	"$image" -test.v -test.timeout 30m -test.run "${1:-Proxy}"
