.PHONY: check-web

check: check-web

check-web:
	$(MAKE) -C web setup check

MEMORY ?= /dev/shm

.PHONY: extra

extra:
	SENDROOM_KILLS=60 go test -count=1 -v -timeout 20m -run 'Kills|FullDisk|WithoutTheProgram' ./cmd/sendroom
	SENDROOM_BUDGETS=1 TMPDIR=$(MEMORY) go test -count=1 -v -timeout 20m -run 'Budgets|ManyTransfers' ./cmd/sendroom
	go test -run '^$$' -fuzz FuzzAnyLinkIsReadOrRefused -fuzztime 60s ./internal/format
	scripts/proxies.sh
	scripts/container.sh
