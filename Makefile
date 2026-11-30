.PHONY: lint test check build sample parse

DAYS ?= 3

lint:
	@unformatted=$$(gofmt -l .); if [ -n "$$unformatted" ]; then echo "gofmt needed:"; echo "$$unformatted"; exit 1; fi
	go vet ./...

test:
	go test -race ./...

check: lint test

build:
	go build -o bin/zugzwang ./cmd/zugzwang

# Both read .env through internal/config; variables already set win over it.
sample:
	@test -n "$(MONTH)" || { echo "usage: make sample MONTH=YYYY-MM [DAYS=n]"; exit 2; }
	go run ./cmd/zugzwang sample -month "$(MONTH)" -days "$(DAYS)"

parse:
	@test -n "$(IN)" && test -n "$(OUT)" || { echo "usage: make parse IN=<pgn or pgn.zst> OUT=<dir>"; exit 2; }
	go run ./cmd/zugzwang parse -in "$(IN)" -out "$(OUT)"
