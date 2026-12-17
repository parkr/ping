PKG=github.com/parkr/ping/v2
REV:=$(shell git rev-parse HEAD)

all: fmt build test

deps:
	go mod download

fmt:
	go fmt $(PKG)/...

build:
	go build $(PKG)

testdeps:
	go build $(PKG)/cmd/ping-initialize-db

test: testdeps
	. script/test-env && go test -v ./...

docker-build:
	docker build -t parkr/ping:$(REV) .

docker-test: docker-build
	docker run --name=ping-test --rm -it -p 127.0.0.1:8000:8000 parkr/ping:$(REV)

docker-release: docker-build
	docker push parkr/ping:$(REV)

dive: docker-build
	dive parkr/ping:$(REV)
