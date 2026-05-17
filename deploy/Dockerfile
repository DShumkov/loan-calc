# syntax=docker/dockerfile:1.6

# ---- build ----
FROM golang:1.26-alpine AS build
WORKDIR /src
RUN apk add --no-cache git
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" \
    -o /out/server ./cmd/server
# Build the migrate binary into the same image so the migration Job
# can reuse this image without a separate build.
RUN GOBIN=/out CGO_ENABLED=0 go install -tags 'postgres' \
    github.com/golang-migrate/migrate/v4/cmd/migrate@v4.18.1

# ---- runtime ----
FROM gcr.io/distroless/static-debian12:nonroot
WORKDIR /app
COPY --from=build /out/server /app/server
COPY --from=build /out/migrate /app/migrate
COPY db/migrations /app/migrations
USER nonroot:nonroot
EXPOSE 50051 8080
ENTRYPOINT ["/app/server"]
