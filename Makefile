BIN := bin/go-pc-remote
VERSION ?= 0.1.0
PKG := ./package.sh

.PHONY: build run mock tidy test vet clean deb appimage package

build:
	go build -o $(BIN) ./cmd/go-pc-remote

run: build
	./$(BIN) serve

mock: build
	./$(BIN) mock

tidy:
	go mod tidy

vet:
	go vet ./...

test:
	go test ./...

deb:
	VERSION=$(VERSION) $(PKG) deb

appimage:
	VERSION=$(VERSION) $(PKG) appimage

package:
	VERSION=$(VERSION) $(PKG) all

clean:
	rm -rf bin dist
