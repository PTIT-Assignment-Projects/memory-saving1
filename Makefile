SHELL := /bin/bash
SQLC ?= sqlc
KUBECTL ?= kubectl

.PHONY: build test test-integration vet fmt sqlc migrate-up check-migrations render render-observability docker-build

build:
	go build -trimpath -ldflags "-s -w -X main.version=dev" -o bin/kyuc ./cmd/kyuc

vet:
	go vet ./...

fmt:
	gofmt -w cmd internal

test:
	go test ./...

# Cần Postgres: export KYUC_TEST_DATABASE_URL=postgres://kyuc:kyuc@localhost:5432/kyuc_test?sslmode=disable
test-integration:
	KYUC_TEST_DATABASE_URL="$${KYUC_TEST_DATABASE_URL:?set KYUC_TEST_DATABASE_URL}" go test ./...

sqlc:
	$(SQLC) generate

# Cần đủ 4 biến KYUC_*_DATABASE_URL (có thể trỏ cùng một database, migrate tự tạo schema).
migrate-up:
	go run ./cmd/kyuc migrate --service all

check-migrations:
	BASE_REF="$${BASE_REF:-}" ./scripts/check-migrations.sh

render:
	$(KUBECTL) kustomize deploy/k8s/overlays/local >/dev/null
	$(KUBECTL) kustomize deploy/k8s/observability >/dev/null
	@echo "kustomize render OK"

render-observability:
	$(KUBECTL) kustomize deploy/k8s/observability

docker-build:
	docker build -t kyuc:local .
