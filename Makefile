-include .env.local
export

PROJECT_REPO=github.com/sergeyslonimsky/elara

build-fe:
	@npm --prefix ./web run build

.PHONY: lint
lint:
	@buf format -w
	@buf lint
	@govulncheck ./...
	@golangci-lint run --fix
	@npm --prefix ./web run format
	@npm --prefix ./web run lint:fix
	@helm lint helm/elara

.PHONY: test
test: test-go test-react

.PHONY: test-go
test-go:
	@go tool gotestsum --hide-summary=output -- -race -count=1 -shuffle=on ./...

.PHONY: test-integration
test-integration:
	@go tool gotestsum --hide-summary=output -- -race -count=1 -shuffle=on -tags=integration ./...

.PHONY: test-all
test-all: test-react test-integration

# Differential etcd conformance (separate module under test/conformance):
# the same clientv3 scenarios against an embedded etcd and Elara. Needs
# web/dist like any build of the main module.
.PHONY: conformance
conformance:
	@cd test/conformance && go vet ./... && golangci-lint run ./... && go test -race -count=1 ./...

.PHONY: test-react
test-react:
	@npm --prefix ./web run test

# Benchmarks are opt-in and never part of `make test`: -bench is off by default,
# and the _Durable cases fsync on every write, so a full run takes minutes.
#
# -count=6 is the minimum that gives benchstat enough samples to report a
# confidence interval instead of a single noisy number.
.PHONY: bench
bench:
	@go test -run='^$$' -bench=. -benchmem -count=6 ./internal/... | tee benchmarks.txt

# Fast smoke run — proves the benchmarks still compile and pass, without
# producing numbers worth comparing.
.PHONY: bench-quick
bench-quick:
	@go test -run='^$$' -bench=. -benchmem -benchtime=10x ./internal/...

# Compare a previous run against the current benchmarks.txt, e.g.
#   git stash && make bench && mv benchmarks.txt base.txt && git stash pop
#   make bench && make bench-compare BASE=base.txt
.PHONY: bench-compare
bench-compare:
	@go tool benchstat $(BASE) benchmarks.txt

.PHONY: generate
generate:
	@buf generate
	@go generate ./...

.PHONY: proto-breaking
proto-breaking:
	@buf breaking --against '.git#branch=master'

# Prepend the CHANGELOG.md entry for a final release, before tagging it:
#   make changelog VERSION=v0.10.0
# The entry runs from the previous final release and folds in the commits of
# its release candidates. cliff.toml's tag_pattern also matches rc tags (the
# release workflow needs that for rc notes), so the pattern is narrowed here;
# without it the entry would start at the last rc and come out nearly empty.
.PHONY: changelog
changelog:
	@echo "$(VERSION)" | grep -Eq '^v[0-9]+\.[0-9]+\.[0-9]+$$' || \
		{ echo "usage: make changelog VERSION=vX.Y.Z (final releases only; rc tags get no entry)"; exit 1; }
	@git-cliff --tag-pattern '^v[0-9]+\.[0-9]+\.[0-9]+$$' --unreleased --tag $(VERSION) --prepend CHANGELOG.md

# Local smoke test of the release image: builds the final Docker image with
# DEMO_MODE (sample namespaces/configs/schemas and simulated etcd clients are
# seeded on start) and runs it on :8080 (UI/API) and :2379 (etcd gRPC).
# The container is --rm with no volume, so every run starts from a fresh seed.
#
# Both auth surfaces are on by default so the full UI is reachable: UI
# basic-auth (users/groups pages) and etcd token auth (tokens page). The
# bootstrap admin must change its password on first sign-in, every run.
# Token auth stays out of the image itself: the docs quickstart runs
# `docker run elara:demo` and then plain `etcdctl` without a token.
#   make run-demo                    # sign in as $(DEMO_ADMIN_EMAIL)
#   make run-demo DEMO_AUTH=false    # open instance, no login, no tokens
DEMO_IMAGE          ?= elara:demo
DEMO_AUTH           ?= true
DEMO_ADMIN_EMAIL    ?= admin@elara.local
DEMO_ADMIN_PASSWORD ?= elara-demo-password

ifeq ($(DEMO_AUTH),true)
DEMO_AUTH_ENV = -e UI_AUTH_ENABLED=true -e UI_AUTH_TYPE=basic-auth \
	-e CLIENT_AUTH_ENABLED=true \
	-e UI_AUTH_BASICAUTH_USERNAME=$(DEMO_ADMIN_EMAIL) \
	-e UI_AUTH_BASICAUTH_PASSWORD=$(DEMO_ADMIN_PASSWORD)
else
DEMO_AUTH_ENV = -e UI_AUTH_ENABLED=false -e CLIENT_AUTH_ENABLED=false
endif

.PHONY: build-demo
build-demo:
	@docker build \
		--build-arg DEMO_MODE=true \
		--build-arg VERSION=demo \
		--build-arg COMMIT=$$(git rev-parse --short HEAD) \
		--build-arg DATE=$$(date -u +%Y-%m-%dT%H:%M:%SZ) \
		-t $(DEMO_IMAGE) .

.PHONY: run-demo
run-demo: build-demo
	@echo "Elara demo: http://localhost:8080  (etcd: localhost:2379)"
ifeq ($(DEMO_AUTH),true)
	@echo "Sign in as $(DEMO_ADMIN_EMAIL) / $(DEMO_ADMIN_PASSWORD)"
	@echo "etcd requires a token: issue one on the Tokens page, then"
	@echo "  etcdctl --user '<token username>:<raw token>' get --prefix /"
endif
	@docker run --rm -it --name elara-demo \
		-p 8080:8080 -p 2379:2379 \
		$(DEMO_AUTH_ENV) \
		$(DEMO_IMAGE)
