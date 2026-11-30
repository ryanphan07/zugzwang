.PHONY: lint test check build

lint:
	@unformatted=$$(gofmt -l .); if [ -n "$$unformatted" ]; then echo "gofmt needed:"; echo "$$unformatted"; exit 1; fi
	go vet ./...

test:
	go test -race ./...

check: lint test

build:
	go build -o bin/zugzwang ./cmd/zugzwang
