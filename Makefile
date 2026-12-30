.PHONY: build next-build test

build:
	docker build -t quilt:local .

next-build: build

test:
	go vet ./...
	go test -race ./...
