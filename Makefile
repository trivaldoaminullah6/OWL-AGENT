BINARY := owl
INSTALL_DIR := $(HOME)/.local/bin

.PHONY: build install test test-race vet clean capture

build:
	go build -ldflags "-X owl-agent/internal/knowledge.DefaultRepoDir=$(CURDIR)/all-md" -o bin/$(BINARY) ./cmd/owl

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
