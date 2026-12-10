BIN := bin/ftb-questgen
LDFLAGS := -X main.version=$(shell git describe --tags --always --dirty 2>/dev/null || echo dev)

.PHONY: build test vet fmt cross clean

PLATFORMS := linux/amd64 linux/arm64 darwin/amd64 darwin/arm64 windows/amd64

build:
	go build -ldflags "$(LDFLAGS)" -o $(BIN) ./cmd/ftb-questgen

test:
	go test ./...

vet:
	go vet ./...

fmt:
	gofmt -l -w .

# cross-compile the release matrix; proves the binary needs no cgo or shell
cross:
	@mkdir -p bin
	@for p in $(PLATFORMS); do \
		goos=$${p%/*}; goarch=$${p#*/}; \
		out=bin/ftb-questgen-$$goos-$$goarch; \
		[ "$$goos" = windows ] && out=$$out.exe; \
		echo "  $$goos/$$goarch"; \
		CGO_ENABLED=0 GOOS=$$goos GOARCH=$$goarch go build -ldflags "$(LDFLAGS)" -o $$out ./cmd/ftb-questgen || exit 1; \
	done

clean:
	rm -rf bin
