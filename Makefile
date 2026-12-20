# dev-<commit>[-dirty] by default, so /healthz and the extension say which build runs.
VERSION ?= dev-$(shell git describe --always --dirty 2>/dev/null || echo unknown)
# staticcheck runs at this version through `go run` (built once, then from
# Go's cache), so `make check` needs nothing on PATH beyond Go. Keep it in
# step with the workflows' install step.
STATICCHECK_VERSION = 2026.2.2

.PHONY: check build test live

check:
	test -z "$$(gofmt -l cmd internal)"
	go vet ./...
	go run honnef.co/go/tools/cmd/staticcheck@$(STATICCHECK_VERSION) ./...
	go test ./...
	node --test internal/web/jstest/*.test.js internal/extension/jstest/*.test.js

test:
	go test ./...
	node --test internal/web/jstest/*.test.js internal/extension/jstest/*.test.js

build:
	CGO_ENABLED=0 go build -trimpath -ldflags "-X github.com/jbigler/railswitch/internal/buildinfo.Version=$(VERSION)" -o railswitch ./cmd/railswitch

# The dashboard on test fixtures, for a look in a browser (internal/web/live_test.go).
live:
	RS_LIVE=1 go test ./internal/web -run '^TestLive$$' -count=1 -timeout 0 -v
