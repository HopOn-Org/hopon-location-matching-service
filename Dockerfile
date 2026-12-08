# Stage 1: Build
FROM golang:1.27.3-bookworm AS builder

WORKDIR /app

RUN apt-get update && \
    apt-get install -y --no-install-recommends \
        gcc libc6-dev pkg-config ca-certificates && \
    rm -rf /var/lib/apt/lists/*

COPY go.mod go.sum ./

RUN go mod download

COPY . .

ARG TARGET=api
ARG VCS_REF=unknown

RUN test "$TARGET" = "api" || test "$TARGET" = "worker"

RUN CGO_ENABLED=1 GOOS=linux GOARCH=amd64 \
    go build -trimpath \
    -ldflags="-s -w" \
    -o /out/hopon \
    ./cmd/${TARGET}


# Stage 2: Runtime
FROM debian:bookworm-slim

RUN apt-get update && \
    apt-get install -y --no-install-recommends \
        ca-certificates tzdata && \
    rm -rf /var/lib/apt/lists/* && \
    groupadd --system hopon && \
    useradd --system --uid 10001 \
        --gid hopon hopon

WORKDIR /app

COPY --from=builder /out/hopon /app/hopon

ARG VCS_REF=unknown
LABEL org.opencontainers.image.revision="${VCS_REF}"

USER hopon

EXPOSE 8090

ENTRYPOINT ["/app/hopon"]
