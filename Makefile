VERSION ?= dev
BINARY := bin/fetchly

.PHONY: build test vet clean

build:
	mkdir -p bin
	go build -trimpath -ldflags "-X main.version=$(VERSION)" -o $(BINARY) ./cmd/fetchly

test:
	go test ./...

vet:
	go vet ./...

clean:
	rm -f $(BINARY)
