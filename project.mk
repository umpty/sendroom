.PHONY: check-web

check: check-web

check-web:
	$(MAKE) -C web setup check
