.PHONY: build install reload test fmt vet clean update-frames web hooks unhooks

BIN := bin/tagent

# Build to a temp file and rename, so a failed build never leaves a broken bin/tagent.
build:
	go build -o $(BIN).new ./cmd/tagent && { [ "$$(uname -s)" != Darwin ] || codesign --force --sign - $(BIN).new; } && mv -f $(BIN).new $(BIN) || { rm -f $(BIN).new; exit 1; }

# tts-server: VieNeu-TTS in Go (internal/vieneu) on 127.0.0.1:8766, in place of tts-server.py when
# copied next to the tts script. Needs libaudiocpp from github.com/0xShug0/audio.cpp built with
# -DAUDIOCPP_BUILD_C_API=ON; AUDIOCPP_LIB is the directory that holds it.
tts-server:
	@test -n "$(AUDIOCPP_LIB)" || { echo "make tts-server: set AUDIOCPP_LIB to the directory of libaudiocpp"; exit 1; }
	CGO_LDFLAGS="-L$(AUDIOCPP_LIB) -Wl,-rpath,$(AUDIOCPP_LIB)" go build -tags audiocpp -o bin/tts-server ./cmd/tts-server

BIN_DIR ?= $(HOME)/.local/bin
# install.sh checkout that ~/.tmux.conf loads the plugin from
SHARE_DIR ?= $(HOME)/.local/share/tagent

# Quick local install: build, link into BIN_DIR, integrate harnesses, reload sidebars.
install: build
	@# A worktree (e.g. a ticket agent) must not repoint the global install to its branch.
	@test "$$(git rev-parse --git-dir)" = "$$(git rev-parse --git-common-dir)" || { echo "make install: run it from the main checkout, not a worktree"; exit 1; }
	mkdir -p $(BIN_DIR)
	ln -sf $(CURDIR)/$(BIN) $(BIN_DIR)/tagent
	mkdir -p $(SHARE_DIR)/bin
	ln -sf $(CURDIR)/$(BIN) $(SHARE_DIR)/bin/tagent
	rsync -a --delete assets/ $(SHARE_DIR)/assets/
	$(BIN) install
	-$(BIN) reload

reload: build
	$(BIN) reload

test:
	go test ./...

fmt:
	go fmt ./...

vet:
	go vet ./...

# Autobuild: a git reference-transaction hook (shared by every worktree, via the common dir)
# runs scripts/autobuild.sh when main moves. Disable per shell with TAGENT_NO_AUTOBUILD=1.
hooks:
	@hook=$$(git rev-parse --git-common-dir)/hooks/reference-transaction; \
	[ -z "$$(git config core.hooksPath)" ] || { echo "make hooks: core.hooksPath is set; install the hook there by hand"; exit 1; }; \
	if [ -e "$$hook" ] && ! grep -q '# tagent-autobuild' "$$hook"; then echo "make hooks: $$hook exists and is not ours; not overwriting"; exit 1; fi; \
	main=$$(cd "$$(git rev-parse --git-common-dir)/.." && pwd -P); \
	mkdir -p "$$(dirname "$$hook")"; \
	printf '%s\n' '#!/bin/sh' '# tagent-autobuild' "[ -f '$$main/scripts/autobuild-hook.sh' ] || exit 0" "exec sh '$$main/scripts/autobuild-hook.sh' \"\$$@\"" > "$$hook"; \
	chmod +x "$$hook"; echo "make hooks: installed $$hook"

unhooks:
	@hook=$$(git rev-parse --git-common-dir)/hooks/reference-transaction; \
	if [ -e "$$hook" ] && grep -q '# tagent-autobuild' "$$hook"; then rm -f "$$hook"; echo "make unhooks: removed $$hook"; fi

# Re-capture every golden frame. Only run after checking the frames by eye.
update-frames: build
	UPDATE_FRAMES=1 go test ./internal/frametest/... -v

clean:
	rm -rf bin

# Build the browser UI into internal/web/dist (embedded by the binary; commit the result).
web:
	cd web && npm install && npm run build
