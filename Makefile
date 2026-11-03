BINARY = finally
PLATFORMS = darwin/amd64 darwin/arm64 linux/amd64 linux/arm64
INSTALL_DIR = $(HOME)/.local/bin

.PHONY: build install test test-integration all clean

build:
	go build -o $(BINARY) .

# Symlink (not copy) so a rebuild updates the installed binary automatically.
install: build
	@mkdir -p $(INSTALL_DIR)
	ln -sf $(CURDIR)/$(BINARY) $(INSTALL_DIR)/$(BINARY)
	@echo "linked $(INSTALL_DIR)/$(BINARY) -> $(CURDIR)/$(BINARY)"

test:
	go test ./... -v -count=1 -race -timeout 120s

# Real tmux + ttyd on a scratch TMUX_TMPDIR, so the suite's kill-server and
# cleanup never reach the live finally sockets in /tmp/tmux-<uid>.
test-integration:
	@dir=$$(mktemp -d /tmp/finally-itest.XXXXXX) && \
	echo "TMUX_TMPDIR=$$dir" && \
	TMUX_TMPDIR=$$dir go test ./... -v -count=1 -race -tags=integration -run 'TestIntegration_|CommanderContract' -timeout 180s

all: clean
	@mkdir -p dist
	@for platform in $(PLATFORMS); do \
		os=$$(echo $$platform | cut -d/ -f1); \
		arch=$$(echo $$platform | cut -d/ -f2); \
		echo "Building $$os/$$arch..."; \
		GOOS=$$os GOARCH=$$arch go build -o dist/$(BINARY)-$$os-$$arch . ; \
	done
	@echo "Done. Binaries in dist/"

clean:
	rm -f $(BINARY)
	rm -rf dist/
