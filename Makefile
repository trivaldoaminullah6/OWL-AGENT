BINARY := owl
INSTALL_DIR := $(HOME)/.local/bin
LDFLAGS_X := -X owl-agent/internal/knowledge.DefaultRepoDir=$(CURDIR)/all-md

.PHONY: build build-debug install test test-race vet clean capture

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
	rm -rf bin

capture:
	./scripts/capture.sh
