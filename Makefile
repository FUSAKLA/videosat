VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS := -s -w -X main.version=$(VERSION)
DEV_DATA ?= ./dev-data
# the downloader refuses a relative path, so this one is made absolute
DEV_VIDEO ?= $(abspath $(DEV_DATA)/video)
DEV_ENV  := VIDEOSAT_DATA_DIR=$(DEV_DATA) VIDEOSAT_ADDR=:8080 VIDEOSAT_ADMIN_PIN=123456 \
            VIDEOSAT_VIDEO_DIR=$(DEV_VIDEO) \
            VIDEOSAT_TLS_SELF_SIGNED=true VIDEOSAT_TLS_ADDR=:8443 \
            VIDEOSAT_API_TOKEN=dev-token-dev-token-dev-token-dev-token

# local settings that are not committed (e.g. VIDEOSAT_TMDB_KEY=...), read by make run
-include .env.local
export

# the production Raspberry Pi: set VIDEOSAT_PROD_SSH=user@address in .env.local (not committed), or pass HOST=user@address
HOST ?= $(VIDEOSAT_PROD_SSH)

.PHONY: test build build-arm64 build-local release-binaries run test-on-pi deploy restart status

test:
	go vet ./...
	@test -z "$$(gofmt -l .)" || (gofmt -l . && echo "gofmt: unformatted files" && exit 1)
	go test ./...
	bash deploy/deploy_test.sh

build:
	mkdir -p dist
	CGO_ENABLED=0 GOOS=linux GOARCH=arm GOARM=7 go build -ldflags "$(LDFLAGS)" -o dist/videosat-armv7 ./cmd/videosat

build-arm64:
	mkdir -p dist
	CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -ldflags "$(LDFLAGS)" -o dist/videosat-arm64 ./cmd/videosat

# the binaries of a release: 64bit ARM (Raspberry Pi 3/4/5 with a 64bit system), 32bit ARM (Raspberry Pi with a 32bit system), x86-64; with checksums
release-binaries:
	rm -rf dist/release && mkdir -p dist/release
	CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -ldflags "$(LDFLAGS)" -o dist/release/videosat-linux-arm64 ./cmd/videosat
	CGO_ENABLED=0 GOOS=linux GOARCH=arm GOARM=7 go build -ldflags "$(LDFLAGS)" -o dist/release/videosat-linux-armv7 ./cmd/videosat
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -ldflags "$(LDFLAGS)" -o dist/release/videosat-linux-amd64 ./cmd/videosat
	cd dist/release && sha256sum videosat-linux-* > SHA256SUMS

build-local:
	mkdir -p dist
	CGO_ENABLED=0 go build -ldflags "$(LDFLAGS)" -o dist/videosat ./cmd/videosat

run:
	mkdir -p $(DEV_VIDEO)
	$(DEV_ENV) go run ./cmd/videosat serve

# Every package gets its test binary in dist/tests/<package path>/pkg.test, next to a copy of its testdata/ and with web/js and web/css
# beside the tree (some tests read ../../web/...), and the binary is run from its own directory, as `go test` does.
TEST_GOARCH ?= arm64

test-on-pi:
	@test -n "$(HOST)" || (echo "usage: make test-on-pi HOST=pi@address" && exit 1)
	rm -rf dist/tests && mkdir -p dist/tests
	for pkg in $$(go list ./...); do \
	  rel=$${pkg#videosat}; rel=$${rel#/}; rel=$${rel:-.}; \
	  dir=$$(go list -f '{{.Dir}}' $$pkg); \
	  mkdir -p dist/tests/$$rel; \
	  CGO_ENABLED=0 GOOS=linux GOARCH=$(TEST_GOARCH) go test -c -o dist/tests/$$rel/pkg.test $$pkg || exit 1; \
	  if [ -d $$dir/testdata ]; then cp -r $$dir/testdata dist/tests/$$rel/; fi; \
	done
	mkdir -p dist/tests/web && cp -r web/js web/css dist/tests/web/
	rsync -a --delete dist/tests/ $(HOST):/tmp/videosat-tests/
	ssh $(HOST) 'cd /tmp/videosat-tests && for t in $$(find . -name pkg.test | sort); do d=$$(dirname $$t); echo "== $$d"; (cd $$d && ./pkg.test) || exit 1; done'

deploy: build-arm64
	@test -n "$(HOST)" || (echo "usage: make deploy HOST=pi@address" && exit 1)
	deploy/deploy.sh $(HOST) dist/videosat-arm64

# restarts only the videosat service on the Pi (not the Pi itself)
restart:
	@test -n "$(HOST)" || (echo "usage: make restart HOST=pi@address" && exit 1)
	ssh -t $(HOST) 'sudo systemctl restart videosat && sleep 3 && systemctl is-active videosat'

# is the service running, since when, and since when does the Pi itself run (a reboot shows as a fresh time)
status:
	@test -n "$(HOST)" || (echo "usage: make status HOST=pi@address" && exit 1)
	ssh $(HOST) 'systemctl is-active videosat; systemctl show videosat -p ActiveEnterTimestamp; echo -n "Pi up since: "; uptime -s'
