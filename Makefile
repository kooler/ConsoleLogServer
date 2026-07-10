.PHONY: all build server cli css test vet lint fmt tidy docker clean

BIN_DIR := bin

all: build

## build: compile the server and CLI into ./bin
build: server cli

## server: build the gateway
server:
	go build -o $(BIN_DIR)/cls-server ./cmd/cls-server

## cli: build the query CLI
cli:
	go build -o $(BIN_DIR)/cls ./cmd/cls

## css: recompile web/app.css from tailwind sources
css:
	sh tailwind/build.sh

## test: run the test suite with the race detector
test:
	go test -race ./...

## vet: run go vet
vet:
	go vet ./...

## lint: run golangci-lint (must be installed)
lint:
	golangci-lint run

## fmt: format all Go sources
fmt:
	gofmt -w .

## tidy: tidy go.mod/go.sum
tidy:
	go mod tidy

## docker: build the production image
docker:
	docker build -t cls .

## clean: remove build artifacts
clean:
	rm -rf $(BIN_DIR)
