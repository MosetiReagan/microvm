SHELL := /bin/bash
BINS := server worker host-agent microvm-registry
.PHONY: build test unit integration e2e web dev clean release verify
build:
	@mkdir -p bin
	@for name in $(BINS); do go build -trimpath -o bin/$$name ./cmd/$$name || exit; done
unit:
	go test ./...
test:
	./scripts/test-db.sh go test -race -count=1 ./...
	PYTHONPATH=sdk/python python3 -m unittest discover -s sdk/python/tests -v
integration:
	./scripts/test-db.sh go test -race -count=1 ./internal/api
web:
	npm ci --prefix web --no-audit --no-fund
	npm run --prefix web build
e2e: build
	./scripts/test-db.sh python3 tests/e2e/lifecycle.py
verify: test build
	go vet ./...
	@test -z "$$(gofmt -l cmd internal pkg)" || (gofmt -l cmd internal pkg; exit 1)
	python3 scripts/check-migrations.py
dev: build
	./scripts/dev.sh
release:
	./scripts/release.sh
clean:
	rm -rf bin dist web/dist
