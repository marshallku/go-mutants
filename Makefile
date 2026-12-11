BUILD_VERSION := $(shell git describe --tags --always --dirty)
LDFLAGS := -X github.com/marshallku/go-mutants/internal/app.version=$(BUILD_VERSION)

.PHONY: build test lint release

build:
	go build -ldflags "$(LDFLAGS)" -o bin/go-mutants ./cmd/go-mutants

test:
	go test -count=1 ./...

lint:
	@unformatted="$$(gofmt -l .)"; if [ -n "$$unformatted" ]; then echo "gofmt would change:"; echo "$$unformatted"; exit 1; fi
	go vet ./...

release:
	scripts/release.sh $(VERSION)
