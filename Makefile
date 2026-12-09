VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
COMMIT  ?= $(shell git rev-parse HEAD 2>/dev/null)
PKG     := github.com/theryecatcher/gopodsync/internal/buildinfo
LDFLAGS := -s -w -X $(PKG).Version=$(VERSION) -X $(PKG).Commit=$(COMMIT)

.PHONY: build release test lint vet clean

build:
	CGO_ENABLED=0 go build -trimpath -ldflags "$(LDFLAGS)" -o bin/gopodsync ./cmd/gopodsync

release:
	./scripts/build-release.sh --version "$(VERSION)" --commit "$(COMMIT)"

test:
	go test ./...

vet:
	go vet ./...

lint: vet
	golangci-lint run

clean:
	rm -rf bin dist
