.PHONY: all build test lint cover live flaky snapshots clean

all: lint test build

build:
	go build -o bin/kcodex ./cmd/kcodex

# Tests run in a shuffled order: a test that leans on one run before it
# fails here, not on someone else's machine. The seed is printed with -v;
# -shuffle=SEED runs that order again. The timeout is that of a package;
# session takes minutes with the race detector, more on a slow machine.
test:
	go test -race -shuffle=on -timeout 20m ./...

lint:
	@out=$$(gofmt -l .); if [ -n "$$out" ]; then echo "gofmt needed:"; echo "$$out"; exit 1; fi
	go vet ./...

# live holds kcodex to the real API (11 requests or so; needs
# OPENAI_API_KEY): the fake model (TestLive, 4), the stream reader
# (TestLiveStream, 1), the fake server (TestLiveReplay, 1; TestLiveLite,
# 2: Responses Lite and its terms) and the agent loop (TestLiveTurn, 3 if
# the model goes straight to the number).
live:
	KCODEX_LIVE=1 go test ./model/... ./codexapi/... ./engine/... -run '^TestLive' -count=1 -v

# flaky runs tests again and again, shuffled, with the race detector: a
# test that fails now and then fails here. make flaky RUN=TestSteer
# PKG=./session N=200. The race detector slows goroutines down and changes
# which one runs first: run it once more without, make flaky RACE=.
N ?= 50
PKG ?= ./...
RUN ?= .
RACE ?= -race
flaky:
	go test $(RACE) -shuffle=on -count=$(N) -run '$(RUN)' $(PKG)

# snapshots rewrites the context snapshots (testdata/snapshots/*.snap)
# after a change that was meant to change what the model sees, and the
# config's schema (config/config.schema.json) after a change to its keys.
# Read the diff before committing it.
snapshots:
	KCODEX_UPDATE_SNAPSHOTS=1 go test -count=1 ./...
	git status --short -- '*.snap' config/config.schema.json
	git diff --stat -- '*.snap' config/config.schema.json

cover:
	go test -race -timeout 20m -coverprofile=coverage.out ./...
	go tool cover -func=coverage.out | tail -1

clean:
	rm -rf bin coverage.out
