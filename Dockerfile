# syntax=docker/dockerfile:1.7

# ---- Frontend (Next.js static export) ----
FROM --platform=$BUILDPLATFORM node:22-bookworm-slim AS frontend-build
WORKDIR /src/frontend
COPY frontend/package.json frontend/package-lock.json ./
RUN npm ci --no-audit --no-fund
COPY frontend/ ./
RUN npm run build

# ---- Go control plane ----
FROM --platform=$BUILDPLATFORM golang:1.24-bookworm AS go-build
ARG TARGETOS=linux
ARG TARGETARCH
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
COPY --from=frontend-build /src/frontend/dist ./frontend/dist
RUN CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} go build -ldflags="-s -w" -o /out/spearhook . \
    && CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} go build -ldflags="-s -w" -o /out/migrate-db ./cmd/migrate-db \
    && CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} go build -trimpath -ldflags="-s -w" -o /out/spearhook-runtime ./cmd/spearhook-runtime

# ---- Runtime with headless Chromium for SPA / QR clone ----
FROM alpine:3.20
RUN apk add --no-cache \
        ca-certificates \
        chromium \
        font-liberation \
        tzdata

WORKDIR /app
COPY --from=go-build /out/spearhook /app/spearhook
COPY --from=go-build /out/migrate-db /app/migrate-db
COPY --from=go-build /out/spearhook-runtime /app/spearhook-runtime
COPY config.yaml.example /app/config.yaml.example
RUN mkdir -p /app/data

ENV CHROME_PATH=/usr/bin/chromium \
    TERM=dumb \
    TZ=Asia/Shanghai

EXPOSE 8000
VOLUME ["/app/data"]
ENTRYPOINT ["/app/spearhook"]
