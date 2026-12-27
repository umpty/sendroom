.PHONY: check-web

check: check-web

check-web:
	$(MAKE) -C web setup check

.PHONY: extra

extra:
	SENDROOM_KILLS=60 SENDROOM_BUDGETS=1 go test -count=1 -v -timeout 40m -run 'Kills|FullDisk|WithoutTheProgram|Budgets|ManyTransfers' ./cmd/sendroom
	go test -run '^$$' -fuzz FuzzAnyLinkIsReadOrRefused -fuzztime 60s ./internal/format
	scripts/proxies.sh
	scripts/container.sh
