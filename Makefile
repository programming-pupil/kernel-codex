.PHONY: all build test lint cover live clean

all: lint test build

build:
	go build -o bin/kcodex ./cmd/kcodex

test:
	go test -race ./...

lint:
	@out=$$(gofmt -l .); if [ -n "$$out" ]; then echo "gofmt needed:"; echo "$$out"; exit 1; fi
	go vet ./...

# live holds kcodex to the real API (8 requests or so; needs
# OPENAI_API_KEY): the fake model (TestLive, 4), the stream reader
# (TestLiveStream, 1) and the agent loop (TestLiveTurn, 3 if the model goes
# straight to the number).
live:
	KCODEX_LIVE=1 go test ./model/... ./engine/... -run '^TestLive' -count=1 -v

cover:
	go test -race -coverprofile=coverage.out ./...
	go tool cover -func=coverage.out | tail -1

clean:
	rm -rf bin coverage.out
