SHELL := /bin/bash
GOBIN ?= $(shell go env GOPATH)/bin
export PATH := $(GOBIN):$(PATH)

POSTGRES_DSN ?= postgres://calc:calc@localhost:5432/calc?sslmode=disable

.DEFAULT_GOAL := help

.PHONY: help tools proto build test test-integration run lint docker migrate-up migrate-down clean minikube-build minikube-rebuild minikube-start minikube-test minikube-stop minikube-psql minikube-rows

help:
	@echo "Loan PMT gRPC service — make targets"
	@echo
	@echo "Build / test:"
	@echo "  tools             Install buf, protoc plugins, migrate"
	@echo "  proto             Generate Go code from .proto files"
	@echo "  build             Build server binary into bin/"
	@echo "  test              Run unit tests with -race"
	@echo "  test-integration  Run integration tests (needs POSTGRES_DSN)"
	@echo "  run               Build and run server locally"
	@echo "  clean             Remove bin/"
	@echo
	@echo "Database:"
	@echo "  migrate-up        Apply migrations against POSTGRES_DSN"
	@echo "  migrate-down      Roll back one migration"
	@echo
	@echo "Containers:"
	@echo "  docker            Build image with docker (tag calc:dev)"
	@echo
	@echo "Minikube:"
	@echo "  minikube-build    Build image inside minikube (only if sources changed)"
	@echo "  minikube-rebuild  Force rebuild image regardless of stamp"
	@echo "  minikube-start    Deploy to minikube + port-forward :50051"
	@echo "  minikube-test     Send a sample gRPC request via grpcurl (override AMOUNT/RATE_BPS/N/CURRENCY/DATA/ADDR)"
	@echo "  minikube-stop     Tear down the deployment"
	@echo "  minikube-psql     Open psql shell against in-cluster Postgres"
	@echo "  minikube-rows     Show last 10 audit rows"
	@echo
	@echo "Variables:"
	@echo "  POSTGRES_DSN      (default: $(POSTGRES_DSN))"

tools:
	go install github.com/bufbuild/buf/cmd/buf@latest
	go install google.golang.org/protobuf/cmd/protoc-gen-go@latest
	go install google.golang.org/grpc/cmd/protoc-gen-go-grpc@latest
	go install -tags 'postgres' github.com/golang-migrate/migrate/v4/cmd/migrate@latest

proto:
	buf generate

build:
	CGO_ENABLED=0 go build -o bin/server ./cmd/server

test:
	go test -race -count=1 ./...

test-integration:
	POSTGRES_TEST_DSN=$(POSTGRES_DSN) go test -race -count=1 -tags=integration ./...

run: build
	POSTGRES_DSN=$(POSTGRES_DSN) ./bin/server

migrate-up:
	migrate -path db/migrations -database "$(POSTGRES_DSN)" up

migrate-down:
	migrate -path db/migrations -database "$(POSTGRES_DSN)" down 1

docker:
	docker build -f deploy/Dockerfile -t calc:dev .

clean:
	rm -rf bin .minikube-build.stamp

minikube-build: .minikube-build.stamp

# Sources that should trigger a rebuild. Listed explicitly via $(shell find ...)
# so adding/removing files is picked up automatically.
MINIKUBE_BUILD_SRCS := \
  deploy/Dockerfile \
  go.mod go.sum \
  $(shell find cmd internal proto db -type f 2>/dev/null)

.minikube-build.stamp: $(MINIKUBE_BUILD_SRCS)
	@command -v minikube >/dev/null || { echo "minikube not found"; exit 1; }
	@# Build directly in minikube's container runtime. This sidesteps the
	@# known containerd issue where images loaded via `minikube image load`
	@# (tar) are not always recognised by the kubelet's image presence
	@# check, leaving pods stuck in ImagePullBackOff even though crictl
	@# shows the image present.
	minikube image build -f deploy/Dockerfile -t calc:dev .
	@touch $@

minikube-rebuild:
	@rm -f .minikube-build.stamp
	@$(MAKE) minikube-build

minikube-start: minikube-build
	kubectl apply -k deploy/k8s
	@# Kick anything stuck in ImagePullBackOff or running an older image
	@# from a previous attempt so they pick up the freshly built one.
	-kubectl -n calc delete job calc-migrate --ignore-not-found
	-kubectl -n calc delete pod -l app=calc --ignore-not-found
	kubectl apply -k deploy/k8s
	kubectl -n calc rollout status deploy/calc --timeout=180s
	@echo
	@echo "Ready. Port-forwarding gRPC on :50051 (Ctrl-C to stop)..."
	@# Kill any stale port-forward holding :50051 from a previous run.
	@pid=$$(lsof -nP -iTCP:50051 -sTCP:LISTEN -t 2>/dev/null); \
	  if [ -n "$$pid" ]; then echo "killing stale listener pid $$pid"; kill $$pid; sleep 1; fi
	kubectl -n calc port-forward svc/calc 50051:50051

## Defaults for minikube-test; override on the CLI, e.g.:
##   make minikube-test AMOUNT=30000000 RATE_BPS=900 N=60
##   make minikube-test CURRENCY=AUD
## or pass a fully-formed payload:
##   make minikube-test DATA='{"loan_amount_cents":1,"annual_interest_bps":0,"number_of_payments":1}'
AMOUNT   ?= 15000000
RATE_BPS ?= 600
N        ?= 300
CURRENCY ?=
ADDR     ?= localhost:50051
CURRENCY_FIELD := $(if $(CURRENCY),$(strip ,) "currency": "$(CURRENCY)")
DATA ?= {"loan_amount_cents": $(AMOUNT), "annual_interest_bps": $(RATE_BPS), "number_of_payments": $(N)$(CURRENCY_FIELD)}

minikube-test:
	@command -v grpcurl >/dev/null || { echo "grpcurl not found"; exit 1; }
	@echo "→ $(ADDR)  $(DATA)"
	grpcurl -plaintext \
	  -d '$(DATA)' \
	  $(ADDR) \
	  loan.v1.LoanCalculator/CalculateMonthlyRepayment

minikube-stop:
	-kubectl delete -k deploy/k8s

minikube-psql:
	kubectl -n calc exec -it postgres-0 -- psql -U calc -d calc

minikube-rows:
	kubectl -n calc exec postgres-0 -- psql -U calc -d calc -c \
	  'SELECT id, loan_amount, annual_interest_bps, number_of_payments, monthly_repayment, currency, created_at FROM calculations ORDER BY created_at DESC LIMIT 10;'
