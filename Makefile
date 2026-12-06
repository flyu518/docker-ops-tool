BINARY := build/docker-ops

.PHONY: build test vet fmt clean doctor migrate run

build:
	mkdir -p build
	CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o $(BINARY) ./cmd/docker-ops

test:
	go test ./...

vet:
	go vet ./...

fmt:
	gofmt -w $$(find . -name '*.go' -not -path './vendor/*')

clean:
	rm -rf build

doctor:
	go run ./cmd/docker-ops doctor

migrate:
	go run ./cmd/docker-ops migrate

run:
	go run ./cmd/docker-ops web
