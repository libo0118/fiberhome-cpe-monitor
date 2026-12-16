# syntax=docker/dockerfile:1

FROM --platform=$BUILDPLATFORM golang:1-bookworm AS builder

ARG TARGETOS=linux
ARG TARGETARCH=amd64

ENV GOTOOLCHAIN=auto
WORKDIR /src

COPY go.mod go.sum ./
RUN go mod download

COPY . .
RUN CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} \
    go build -trimpath -ldflags="-s -w" -o /out/cpe-monitor .

FROM alpine:3.21

LABEL org.opencontainers.image.source="https://github.com/libo0118/fiberhome-cpe-monitor" \
      org.opencontainers.image.description="Lightweight Go dashboard, multi-SIM traffic ledger & PushPlus OTP forwarder for FiberHome 5G CPE (LG6851F)" \
      org.opencontainers.image.licenses="MIT"

RUN apk add --no-cache ca-certificates tzdata \
    && mkdir -p /data

ENV TZ=Asia/Shanghai \
    LISTEN_ADDR=:8090 \
    DB_PATH=/data/cpe.db \
    CPE_HOST=http://192.168.8.1 \
    CPE_USERNAME=admin \
    PUSH_MODE=otp \
    ALLOW_WEB_SETTINGS=true

WORKDIR /data
COPY --from=builder /out/cpe-monitor /usr/local/bin/cpe-monitor

VOLUME ["/data"]
EXPOSE 8090

HEALTHCHECK --interval=30s --timeout=5s --start-period=10s --retries=3 \
  CMD wget -qO- http://127.0.0.1:8090/api/overview >/dev/null || exit 1

ENTRYPOINT ["/usr/local/bin/cpe-monitor"]
