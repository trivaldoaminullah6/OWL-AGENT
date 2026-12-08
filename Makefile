BINARY := owl
INSTALL_DIR := $(HOME)/.local/bin
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS_X := -X main.version=$(VERSION) -X owl-agent/internal/knowledge.DefaultRepoDir=$(CURDIR)/all-md
LDFLAGS_RELEASE := -X main.version=$(VERSION)
RELEASE_TARGETS := linux/amd64 linux/arm64 darwin/amd64 darwin/arm64

.PHONY: build build-debug install test test-race vet clean capture release-local

build:
	go build -trimpath -ldflags="-s -w $(LDFLAGS_X)" -o bin/$(BINARY) ./cmd/owl

build-debug:
	go build -tags owldebug -ldflags="$(LDFLAGS_X)" -o bin/$(BINARY)-debug ./cmd/owl

install: build
	mkdir -p $(INSTALL_DIR)
	rm -f $(INSTALL_DIR)/$(BINARY)
	install -m 0755 bin/$(BINARY) $(INSTALL_DIR)/$(BINARY)

test:
	go test ./...

test-race:
	go test -count=1 -race ./...

vet:
	go vet ./...

clean:
	rm -rf bin dist

release-local:
	rm -rf dist
	mkdir -p dist
	for target in $(RELEASE_TARGETS); do \
		os=$${target%/*}; \
		arch=$${target#*/}; \
		stage=dist/stage-$$os-$$arch; \
		mkdir -p $$stage; \
		CGO_ENABLED=0 GOOS=$$os GOARCH=$$arch go build -trimpath -ldflags="-s -w $(LDFLAGS_RELEASE)" -o $$stage/$(BINARY) ./cmd/owl || exit 1; \
		tar -C $$stage -czf dist/$(BINARY)-$$os-$$arch.tar.gz $(BINARY) || exit 1; \
		rm -rf $$stage; \
	done
	cd dist && sha256sum $(BINARY)-*.tar.gz > checksums.txt

capture:
	./scripts/capture.sh
