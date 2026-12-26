BIN := .work/adju

.PHONY: test build run serve

test:
	go test ./...

build:
	go build -o $(BIN) ./cmd/adju

run:
	go run ./cmd/adju run --repo . --base main --head HEAD

serve:
	go run ./cmd/adju serve
