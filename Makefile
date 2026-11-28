.PHONY: all build test lint cover live clean

all: lint test build

build:
	go build -o bin/kcodex ./cmd/kcodex

test:
	go test -race ./...

lint:
	@out=$$(gofmt -l .); if [ -n "$$out" ]; then echo "gofmt needed:"; echo "$$out"; exit 1; fi
	go vet ./...

# live holds the fake model to the real API (4 requests; needs OPENAI_API_KEY).
live:
	KCODEX_LIVE=1 go test ./model/modeltest -run '^TestLive$$' -count=1 -v

cover:
	go test -race -coverprofile=coverage.out ./...
	go tool cover -func=coverage.out | tail -1

clean:
	rm -rf bin coverage.out
