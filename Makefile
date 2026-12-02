GO      ?= go
CGO_ENABLED ?= 0
BIN     ?= rickroll
VIDEO   ?= rickroll.mp4
ASSETDIR := internal/player/assets
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)

# Smallest → largest. More tiers mean larger binaries but sharper playback on
# large terminals; the player picks the largest tier that fits and falls back
# to scaling the smallest one down.
TIERS := 60x34 78x44 100x56 120x68 160x90

.PHONY: all build asset test vet fmt run clean

all: build

build:
	CGO_ENABLED=$(CGO_ENABLED) $(GO) build -trimpath -ldflags "-s -w -X main.version=$(VERSION)" -o $(BIN) ./cmd/rickroll

# Rebuild every embedded resolution from the source video. Requires ffmpeg.
# The checked-in assets already work without this step.
asset:
	@test -f $(VIDEO) || { echo "missing $(VIDEO)"; exit 1; }
	@set -e; for tier in $(TIERS); do \
		w=$${tier%x*}; h=$${tier#*x}; \
		echo "=== $$tier ==="; \
		$(GO) run ./tools/genasset -video $(VIDEO) -width $$w -height $$h \
			-fps-num 25 -fps-den 2 -out $(ASSETDIR)/rickroll-$$tier.rkf.gz; \
	done

test:
	$(GO) test ./...

vet:
	$(GO) vet ./...

fmt:
	gofmt -w $$(find . -name '*.go' -not -path './.git/*')

run: build
	./$(BIN)

clean:
	rm -f $(BIN)
