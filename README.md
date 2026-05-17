# calc — Loan Repayment gRPC Service

A small Go gRPC microservice that calculates the monthly repayment for a loan
using the Excel **PMT** formula and persists every request + response in
Postgres 18 for audit.

---

## What it does

A single gRPC route:

```
loan.v1.LoanCalculator/CalculateMonthlyRepayment
```

* Input: principal (int64 cents), annual interest rate (int32 basis points),
  number of monthly payments (int32), currency (ISO 4217, default `NZD`).
* Output: monthly repayment (int64 cents), persisted row UUID, calculated-at
  timestamp.
* Side effect: one row inserted into `calculations` containing the inputs,
  the result, the currency and a `TIMESTAMPTZ`.

The PMT formula (end-of-period, future value 0):

```
r = annualBps / 10000 / 12
if r == 0: PMT = principal / n
else:      PMT = principal * r / (1 - (1 + r)^-n)
```

---

## Design notes / trade-offs

* **`cockroachdb/apd/v3` decimal arithmetic, never `float64`.** The package
  boundary is integer (`int64` cents in and out, `int32` basis points in).
  `apd` implements the IEEE 754 / General Decimal Arithmetic spec, which
  matches Postgres `NUMERIC` semantics — so a calculation done in Go and a
  re-derivation done in SQL agree exactly. Working precision is 60 digits
  to absorb `apd.Pow`'s accumulated rounding loss over 30-year terms.
* **Banker's rounding (`HALF_EVEN`).** Standard for large monetary books;
  matches Postgres `NUMERIC` default rounding.
* **Persist before returning.** If the audit insert fails the RPC returns
  `INTERNAL` and the caller gets no result. This optimises for audit-trail
  integrity over latency — every value the service hands out is also
  durably recorded.
* **`NUMERIC(20,2)` in Postgres, never `FLOAT`/`DOUBLE`.** Exact cents.
* **Postgres-in-cluster for the K8s demo.** A real deployment would point
  the Secret's `dsn` at a managed DB (RDS / Cloud SQL / etc.). The
  `StatefulSet` exists only so `kubectl apply -k deploy/k8s` is one command.
* **2 replicas, no PDB.** Adequate for a local minikube/docker-desktop demo;
  in production you'd want ≥3 replicas + `PodDisruptionBudget minAvailable: 2`.

---

## Prerequisites

To **build and run tests**:

| Tool | Minimum version | Purpose |
|---|---|---|
| Go | 1.26 | Build the server, run unit tests |
| `make` | any | Task runner — every workflow has a target |

To **deploy locally with Docker Compose**:

| Tool | Notes |
|---|---|
| Docker (or Podman with `docker compose` shim) | Brings up Postgres + migrate + server |

To **deploy locally to Kubernetes** (recommended for the demo):

| Tool | Notes |
|---|---|
| [`minikube`](https://minikube.sigs.k8s.io/) | v1.32+. Or `kind` / Docker Desktop / `k3d` — adjust image-load step. |
| `kubectl` | v1.28+ |
| Container builder | Either Docker **or** Podman. Podman works fine — see "Podman on minikube" below. |

Useful but optional:

| Tool | Purpose |
|---|---|
| [`grpcurl`](https://github.com/fullstorydev/grpcurl) | Send sample requests; used by `make minikube-test` |
| [`buf`](https://buf.build/) | Regenerate proto stubs (`make tools` installs it) |
| [`golang-migrate`](https://github.com/golang-migrate/migrate) CLI | Run migrations from your shell (`make tools` installs it) |

Install the Go toolchain dependencies (buf, protoc plugins, migrate):

```bash
make tools
```

Run `make` with no arguments to see every available target.

---

## Quickstart — everything in Docker Compose

```bash
cd deploy
docker compose up --build
```

This brings up Postgres 18, runs migrations as a one-shot container, then
starts the server. Hit it from another terminal:

```bash
grpcurl -plaintext \
  -d '{"loan_amount_cents": 15000000, "annual_interest_bps": 600, "number_of_payments": 300, "currency": "AUD"}' \
  localhost:50051 \
  loan.v1.LoanCalculator/CalculateMonthlyRepayment
```

Expected (≈):

```json
{
  "monthlyRepaymentCents": "96645",
  "requestId": "…",
  "calculatedAt": "…"
}
```

Inspect the audit row:

```bash
docker compose exec postgres psql -U calc -d calc -c \
  'SELECT id, loan_amount, annual_interest_bps, number_of_payments, monthly_repayment, currency, created_at FROM calculations ORDER BY created_at DESC LIMIT 5;'
```

---

## Run locally without Docker

```bash
# 1. Start Postgres 18 however you like, then:
export POSTGRES_DSN='postgres://calc:calc@localhost:5432/calc?sslmode=disable'

# 2. Apply the schema
make migrate-up

# 3. Generate proto stubs (only needed if you edit the proto)
make proto

# 4. Run the server
make run
```

---

## Tests

```bash
make test                # unit tests, no external deps
make test-integration    # also runs the Postgres-backed store test
```

The store integration test is build-tag-gated (`-tags=integration`) and
also requires `POSTGRES_TEST_DSN`; on CI without Docker, `make test` is
all you need.

The calc package includes a fuzz target:

```bash
go test -fuzz=FuzzPMT -fuzztime=10s ./internal/calc
```

---

## Deploy to local Kubernetes

### TL;DR (minikube, recommended)

```bash
minikube start                    # any driver works: docker, podman, hyperkit, …
make minikube-start               # build image inside minikube, apply manifests, port-forward
# In another shell:
make minikube-test                # sends a sample gRPC request
```

That's it. `make minikube-start` will:

1. Build the image **directly inside minikube's container runtime** (no separate "load" step — works identically with docker and podman drivers).
2. `kubectl apply -k deploy/k8s` (namespace + Postgres + secret + configmap + migrate Job + Deployment).
3. Wait for the rollout, then `port-forward svc/calc 50051:50051` in the foreground (Ctrl-C to stop).

The build is incremental: subsequent `make minikube-start` runs skip the image build unless something under `cmd/`, `internal/`, `proto/`, `db/`, `deploy/Dockerfile`, `go.mod`, or `go.sum` has changed. Force a rebuild with `make minikube-rebuild`.

### All `make minikube-*` targets

| Target | What it does |
|---|---|
| `make minikube-build` | Build the image inside minikube (skips if sources unchanged). |
| `make minikube-rebuild` | Force a rebuild regardless of stamp. |
| `make minikube-start` | Build (if needed), apply manifests, wait for rollout, port-forward. |
| `make minikube-test` | Send a sample gRPC request. Override `AMOUNT`, `RATE_BPS`, `N`, `CURRENCY`, or `DATA`. |
| `make minikube-psql` | Open an interactive `psql` shell against the in-cluster Postgres. |
| `make minikube-rows` | Print the last 10 audit rows. |
| `make minikube-stop` | `kubectl delete -k deploy/k8s`. |

### Sample sequence

```bash
minikube start
make minikube-start                                    # leave running; port-forward holds
# new terminal
make minikube-test                                     # 150k @ 6% / 25y  -> 96645 cents
make minikube-test AMOUNT=3000000 RATE_BPS=900 N=60    # 30k @ 9% / 5y   -> 62275 cents
make minikube-rows                                     # see the audit rows
make minikube-psql                                     # interactive shell
# done
make minikube-stop
```

### Manual / non-minikube clusters

If you're using `kind`, Docker Desktop, k3d, or want to do it by hand:

```bash
# 1. Build the image into your local docker daemon
docker build -f deploy/Dockerfile -t calc:dev .

# 2. Load it into your cluster
# - kind:                kind load docker-image calc:dev
# - Docker Desktop/k3d:  image is already visible
# - minikube (docker):   minikube image load calc:dev
# - minikube (podman):   use `make minikube-build` instead (see below)

# 3. Apply everything
kubectl apply -k deploy/k8s

# 4. Wait for rollout
kubectl -n calc rollout status deploy/calc

# 5. Port-forward and exercise
kubectl -n calc port-forward svc/calc 50051:50051 &
grpcurl -plaintext \
  -d '{"loan_amount_cents": 15000000, "annual_interest_bps": 600, "number_of_payments": 300}' \
  localhost:50051 \
  loan.v1.LoanCalculator/CalculateMonthlyRepayment
```

To tear it all down:

```bash
kubectl delete -k deploy/k8s
```

### Podman on minikube

There are two known gotchas when minikube is using the podman driver (or you built your image with podman against a docker-driver minikube):

1. **Podman's image store is not minikube's image store.** They are different runtimes; `podman build` puts the image somewhere kubelet can't see, so pods stuck in `ImagePullBackOff` with `pull access denied … docker.io/library/calc:dev` is expected if you just `podman build`.
2. **`minikube image load <tar>` is unreliable on the containerd runtime.** Images appear in `crictl images` but kubelet's image-presence check sometimes rejects them, and pods still try to pull from `docker.io`.

**Fix: don't load — build directly in the cluster's runtime.** That's exactly what `make minikube-build` (and therefore `make minikube-start`) does via `minikube image build -f deploy/Dockerfile -t calc:dev .`. It works the same with the docker driver and the podman driver and avoids both gotchas above.

The Deployment and migration Job both set `imagePullPolicy: IfNotPresent`, so once the image is in minikube's runtime it's used directly without contacting a registry.

> **Distroless + `runAsNonRoot`:** the Deployment sets `runAsUser: 65532` / `runAsGroup: 65532` explicitly. The distroless base image declares its non-root user symbolically (`USER nonroot:nonroot`), but Kubernetes' `runAsNonRoot: true` check requires a numeric UID at admission time. Without the explicit IDs, pods fail with `CreateContainerConfigError: image has non-numeric user`.

### What's in `deploy/k8s/`

| File | Purpose |
|---|---|
| `00-namespace.yaml` | `calc` namespace |
| `10-postgres.yaml` | Demo-only Postgres 18 StatefulSet + headless Service |
| `20-secret.example.yaml` | DB credentials and DSN (replace before real use) |
| `30-configmap.yaml` | Non-secret server config (ports, log level) |
| `40-migrate-job.yaml` | Pre-deploy `golang-migrate` Job (reuses app image) |
| `50-deployment.yaml` | 2-replica Deployment + Service, gRPC + HTTP probes, distroless, non-root, read-only rootfs |
| `kustomization.yaml` | Apply-all entrypoint |

> **Secrets warning:** `20-secret.example.yaml` is checked in for the
> demo so `kubectl apply` works out of the box. **Never** do this in a
> real environment — replace it with sealed-secrets / external-secrets /
> an out-of-band `kubectl create secret`.

---

## Database schema

```sql
CREATE TABLE calculations (
    id                    UUID         PRIMARY KEY,
    loan_amount           NUMERIC(20,2) NOT NULL,
    annual_interest_bps   INTEGER      NOT NULL,
    number_of_payments    INTEGER      NOT NULL,
    monthly_repayment     NUMERIC(20,2) NOT NULL,
    currency              CHAR(3)      NOT NULL,
    created_at            TIMESTAMPTZ  NOT NULL DEFAULT now()
);
```

Migrations live in `db/migrations/` and are applied with `golang-migrate`,
either locally via `make migrate-up` or in-cluster via the migration Job.

---

## Repository layout

```
.
├── cmd/server/             # main: signal handling, wiring, health
├── internal/
│   ├── calc/               # pure PMT function (apd/v3, no float64)
│   ├── server/             # gRPC handler: validate -> calc -> persist
│   ├── store/              # Postgres via pgxpool, NUMERIC round-trip
│   └── genproto/           # generated proto stubs (regen with `make proto`)
├── proto/loan/v1/          # proto definitions
├── db/migrations/          # golang-migrate SQL
├── deploy/
│   ├── Dockerfile          # multi-stage, distroless, non-root
│   ├── docker-compose.yml  # local pg + migrate + server
│   └── k8s/                # kustomize-applied manifests
├── Makefile
├── TIME_LOG.md
└── README.md
```
