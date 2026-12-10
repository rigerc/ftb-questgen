PY    ?= python3
GO    ?= go
RUFF  ?= uvx ruff@0.17.6
GODIR := go/ftb-questgen

.PHONY: test skill-test go-test lint fmt cross ci clean

test: skill-test go-test

skill-test:
	$(PY) skill/scripts/selftest.py --tier all

go-test:
	cd $(GODIR) && $(GO) build ./... && $(GO) vet ./... && $(GO) test ./...

lint:
	test -z "$$(gofmt -l $(GODIR))"
	$(RUFF) check skill
	! grep -rn '"os/exec"' $(GODIR)

fmt:
	gofmt -l -w $(GODIR)

cross:
	$(MAKE) -C $(GODIR) cross

ci: lint test cross

clean:
	rm -rf $(GODIR)/bin
