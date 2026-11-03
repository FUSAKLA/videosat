VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS := -s -w -X main.version=$(VERSION)
DEV_DATA ?= ./dev-data
# the downloader refuses a relative path, so this one is made absolute
DEV_VIDEO ?= $(abspath $(DEV_DATA)/video)
DEV_ENV  := KATALOG_DATA_DIR=$(DEV_DATA) KATALOG_ADDR=:8080 KATALOG_ADMIN_PIN=123456 \
            KATALOG_VIDEO_DIR=$(DEV_VIDEO) \
            KATALOG_API_TOKEN=dev-token-dev-token-dev-token-dev-token

# local settings that are not committed (e.g. KATALOG_TMDB_KEY=...), read by make run
-include .env.local
export

.PHONY: test build build-arm64 build-local run test-on-pi deploy

test:
	go vet ./...
	@test -z "$$(gofmt -l .)" || (gofmt -l . && echo "gofmt: unformatted files" && exit 1)
	go test ./...

build:
	mkdir -p dist
	CGO_ENABLED=0 GOOS=linux GOARCH=arm GOARM=7 go build -ldflags "$(LDFLAGS)" -o dist/katalog-armv7 ./cmd/katalog

build-arm64:
	mkdir -p dist
	CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -ldflags "$(LDFLAGS)" -o dist/katalog-arm64 ./cmd/katalog

build-local:
	mkdir -p dist
	CGO_ENABLED=0 go build -ldflags "$(LDFLAGS)" -o dist/katalog ./cmd/katalog

run:
	mkdir -p $(DEV_VIDEO)
	$(DEV_ENV) go run ./cmd/katalog serve

test-on-pi:
	@test -n "$(HOST)" || (echo "usage: make test-on-pi HOST=pi@address" && exit 1)
	mkdir -p dist/tests
	for pkg in $$(go list ./...); do \
	  name=$$(echo $$pkg | tr '/' '_'); \
	  CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go test -c -o dist/tests/$$name.test $$pkg 2>/dev/null || true; \
	done
	rsync -a dist/tests/ $(HOST):/tmp/katalog-tests/
	ssh $(HOST) 'for t in /tmp/katalog-tests/*.test; do echo "== $$t"; (cd /tmp/katalog-tests && $$t) || exit 1; done'

deploy: build-arm64
	@test -n "$(HOST)" || (echo "usage: make deploy HOST=pi@address" && exit 1)
	deploy/deploy.sh $(HOST) dist/katalog-arm64
