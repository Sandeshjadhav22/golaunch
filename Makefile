VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS := -s -w -X main.version=$(VERSION)

.PHONY: build test race vet fmt image run-server clean

build:            ## Build bin/golaunch
	CGO_ENABLED=0 go build -trimpath -ldflags "$(LDFLAGS)" -o bin/golaunch ./cmd/golaunch

test:             ## Run the tests
	go test ./...

race:             ## Run the tests with the race detector
	go test -race -count=1 ./...

vet:              ## Static checks
	go vet ./...
	@test -z "$$(gofmt -l .)" || (echo "gofmt needed:"; gofmt -l .; exit 1)

fmt:              ## Format the code
	gofmt -w .

image:            ## Build the Docker image
	docker build --build-arg VERSION=$(VERSION) -t ghcr.io/sandeshjadhav22/golaunch:$(VERSION) -t ghcr.io/sandeshjadhav22/golaunch:latest .

run-server: build ## Run a local server with an admin token
	GOLAUNCH_ADMIN_TOKEN=local-admin-token-change-me ./bin/golaunch server

clean:
	rm -rf bin dist
