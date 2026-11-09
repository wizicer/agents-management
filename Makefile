.PHONY: all build install test clean

BINARY_NAME=am

all: build

build:
	go build -o $(BINARY_NAME) ./cmd/am

install:
	go install ./cmd/am

test:
	go test -v ./...

clean:
	rm -f $(BINARY_NAME)
