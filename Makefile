# hollow — computers for bots.
#
#   make            build hollow with the guest agent inside it, install it, prove it runs
#   make build      just produce ./build/hollow
#   make install    put hollow on $PATH
#   make update     stop a running host, reinstall, start it again
#
#   make service    run the host as a systemd service, surviving reboots (Linux)
#   make ship HOST=user@box   build for linux/amd64 and install it there as a service, over ssh
#   make release    the binaries a GitHub release carries, in ./build/release

BINARY  := hollow
BUILD   := build
AGENTS  := internal/host/agents
# --match 'v*' so a feature tag never becomes the version.
VERSION := $(shell git describe --tags --match 'v*' --dirty --always 2>/dev/null || echo dev)
LDFLAGS := -s -w -X main.version=$(VERSION)

# A host carries the agent its desks run: the guest has the host's own
# architecture, under KVM and under Apple's Virtualization framework alike.
HOSTOS   := $(shell go env GOOS)
HOSTARCH := $(shell go env GOARCH)

# On a Mac the binary starts VMs only when it is signed with the
# virtualization entitlement. With a Developer ID on this machine it is
# signed with that and notarized, so it runs on any Mac it is copied to;
# without one it is signed ad hoc, which holds on this machine only.
ENTITLEMENTS   := cmd/hollow/hollow.entitlements
BUNDLE_ID      := dev.justin06lee.hollow
NOTARY_PROFILE ?= justin06lee
SIGN_ID        := $(shell security find-identity -v -p codesigning 2>/dev/null | awk '/"Developer ID Application: / { print $$2; exit }')
RELEASE        := $(BUILD)/release
# The Mac host runs on macOS 13 and later, whatever it is built on.
MACENV         := CGO_ENABLED=1 CGO_CFLAGS=-mmacosx-version-min=13.0 CGO_LDFLAGS=-mmacosx-version-min=13.0

# /usr/local/bin when this machine lets us write there, ~/.local/bin otherwise.
PREFIX ?= $(shell if [ -w /usr/local/bin ]; then echo /usr/local; else echo $(HOME)/.local; fi)
BINDIR := $(PREFIX)/bin

# Command lines of the hosts `make update` stopped, so it can start them again.
RESTART := .make-restart

.PHONY: all build build-linux install uninstall update service unservice ship release \
        test race fmt vet check clean stop-host start-host check-path

# Each host is built around the one agent in $(AGENTS), so no two of these
# recipes may run at once.
.NOTPARALLEL:

# agent,ARCH: the guest agent for linux/ARCH, and only that one, where the
# host's build embeds it.
define agent
	@mkdir -p $(AGENTS)
	@rm -f $(AGENTS)/hollow-agent-*
	CGO_ENABLED=0 GOOS=linux GOARCH=$(1) go build -trimpath -ldflags '$(LDFLAGS)' \
		-o $(AGENTS)/hollow-agent-linux-$(1) ./cmd/hollow-agent
endef

# sign,FILE: sign a Mac binary so that it may start VMs, and have Apple
# notarize it. A bare binary cannot hold the ticket; macOS looks it up.
define sign
	@if [ -n "$(SIGN_ID)" ]; then \
		codesign --force --options runtime --timestamp --identifier $(BUNDLE_ID) \
			--entitlements $(ENTITLEMENTS) --sign "$(SIGN_ID)" $(1) || exit 1; \
		echo "  notarizing $(1)"; \
		rm -f $(1).zip; ditto -c -k $(1) $(1).zip; \
		xcrun notarytool submit $(1).zip --keychain-profile $(NOTARY_PROFILE) --wait 2>&1 | tee $(1).notary; \
		ok=1; grep -q 'status: Accepted' $(1).notary && ok=0; rm -f $(1).zip $(1).notary; \
		[ $$ok = 0 ] || { echo "  $(1) was not notarized (xcrun notarytool log <id> --keychain-profile $(NOTARY_PROFILE) says why)"; exit 1; }; \
	else \
		echo "  no Developer ID on this machine: signing $(1) ad hoc, which holds here only"; \
		codesign --force --identifier $(BUNDLE_ID) --entitlements $(ENTITLEMENTS) --sign - $(1); \
	fi
endef

all: build install check-path
	@echo
	@echo "  hollow $(VERSION) installed to $(BINDIR)/$(BINARY)"
	@echo
	@echo "  run the host:      hollow serve"
	@echo "  build the image:   hollow pull linux"
	@echo "  boot a desk:       hollow new"
	@echo

# The agent runs inside the guest, so it is built for the guest's platform,
# whatever this machine is, and embedded into the host binary. The host hands
# it to every desk at boot, which is why the guest image never has to be
# rebuilt for a new agent.
build:
	$(call agent,$(HOSTARCH))
	@mkdir -p $(BUILD)
ifeq ($(HOSTOS),darwin)
	$(MACENV) go build -trimpath -ldflags '$(LDFLAGS)' -o $(BUILD)/$(BINARY) ./cmd/hollow
	$(call sign,$(BUILD)/$(BINARY))
else
	go build -trimpath -ldflags '$(LDFLAGS)' -o $(BUILD)/$(BINARY) ./cmd/hollow
endif

# The host binary for a Linux machine with KVM, from wherever this is run.
build-linux:
	$(call agent,amd64)
	@mkdir -p $(BUILD)
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags '$(LDFLAGS)' \
		-o $(BUILD)/$(BINARY)-linux-amd64 ./cmd/hollow

# What a release carries: the host for Linux machines with KVM, and the host
# for Macs with Apple silicon, signed and notarized. Run on such a Mac, since
# the Mac host links Apple's framework; nothing here publishes anything.
release:
	@[ "$(HOSTOS)/$(HOSTARCH)" = darwin/arm64 ] || { echo "make release runs on a Mac with Apple silicon: the Mac host is built against Apple's Virtualization framework"; exit 1; }
	@[ -n "$(SIGN_ID)" ] || { echo "make release needs a Developer ID Application identity: an ad hoc signature does not hold on another Mac"; exit 1; }
	@case "$(VERSION)" in *-dirty|*-g*) echo "  note: $(VERSION) is not a tagged commit";; esac
	@rm -rf $(RELEASE) && mkdir -p $(RELEASE)
	$(call agent,amd64)
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags '$(LDFLAGS)' \
		-o $(RELEASE)/$(BINARY)-linux-amd64 ./cmd/hollow
	$(call agent,arm64)
	$(MACENV) go build -trimpath -ldflags '$(LDFLAGS)' \
		-o $(RELEASE)/$(BINARY)-darwin-arm64 ./cmd/hollow
	$(call sign,$(RELEASE)/$(BINARY)-darwin-arm64)
	@echo; echo "  hollow $(VERSION), in $(RELEASE):"; cd $(RELEASE) && shasum -a 256 $(BINARY)-* | sed 's/^/    /'

install: build
	@mkdir -p $(BINDIR)
	install -m 0755 $(BUILD)/$(BINARY) $(BINDIR)/$(BINARY)

uninstall:
	@rm -f $(BINDIR)/$(BINARY)

# Refresh a live install: stop the hosts running the old binary, replace it,
# and start them again with the arguments they had. A systemd service is
# restarted rather than re-run by hand.
update: stop-host uninstall build install start-host check-path
	@echo "  hollow $(VERSION) is live"

stop-host:
	@if command -v systemctl >/dev/null 2>&1 && systemctl is-active --quiet hollow 2>/dev/null; then \
		echo "  stopping the hollow service"; sudo systemctl stop hollow; echo service > $(RESTART); \
	else \
		ps -axo pid=,args= 2>/dev/null | sed 's/^ *//' | grep '[h]ollow serve' > $(RESTART) || true; \
		while read -r pid args; do echo "  stopping host $$pid"; kill "$$pid" 2>/dev/null || true; done < $(RESTART); \
	fi

start-host:
	@if [ "$$(cat $(RESTART) 2>/dev/null)" = service ]; then \
		echo "  starting the hollow service"; sudo systemctl start hollow; \
	else \
		while read -r pid args; do echo "  restarting: $$args"; nohup sh -c "$$args" >/dev/null 2>&1 & done < $(RESTART); \
	fi
	@rm -f $(RESTART)

check-path:
	@case ":$$PATH:" in *":$(BINDIR):"*) ;; *) \
		echo; echo "  $(BINDIR) is not on your PATH; add it:"; echo "      export PATH=\"$(BINDIR):\$$PATH\"";; esac

# The host as a service, installed by the binary itself: its own user in the
# kvm group, state in /var/lib/hollow, QEMU installed if missing. Kept out of
# `make` on purpose — installing something that starts at boot is a bigger
# thing to do to a machine than copying a binary.
service: build
	@sudo $(BUILD)/$(BINARY) service install

unservice:
	@sudo $(BINDIR)/$(BINARY) service uninstall

# Build here, install there as a service. The box that runs VMs is often not
# the machine the code is edited on. HOST is anything ssh reaches:
# root@tenet.makima, me@100.101.102.103.
ship: build-linux
	@test -n "$(HOST)" || { echo "usage: make ship HOST=user@box"; exit 1; }
	@echo "  ship $(BINARY) $(VERSION) -> $(HOST)"
	@ssh "$(HOST)" 'cat > /tmp/hollow.new && chmod 0755 /tmp/hollow.new && \
		if [ "$$(id -u)" = 0 ]; then /tmp/hollow.new service install --quiet >/dev/null; else sudo -n /tmp/hollow.new service install --quiet >/dev/null; fi; \
		rc=$$?; rm -f /tmp/hollow.new; [ $$rc = 0 ] && hollow version' < $(BUILD)/$(BINARY)-linux-amd64

check: fmt vet test race

test:
	@go test ./...

race:
	@go test -race ./... >/dev/null && echo "  race ok"

fmt:
	@gofmt -l . | grep -v '^$$' && { echo "unformatted files above"; exit 1; } || echo "  fmt ok"

vet:
	@go vet ./... && echo "  vet ok"

clean:
	@rm -rf $(BUILD) $(AGENTS)/hollow-agent-* $(RESTART)
