.PHONY: build frontend frontend-install test clean docker-build

BINARY ?= bin/querion

frontend-install:
	cd frontend && npm ci

frontend: frontend-install
	cd frontend && npm run build

# Install/build the React dashboard, then compile a self-contained Go binary.
# The generated assets in internal/ui/dist are embedded with go:embed.
build: frontend
	go build -o $(BINARY) ./cmd/querion

test:
	go test ./...

clean:
	rm -rf bin

docker-build:
	docker build -t querion:local .
