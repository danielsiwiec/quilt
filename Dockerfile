FROM node:24-bookworm-slim AS ui
WORKDIR /app
COPY web/package*.json ./
RUN npm ci
COPY web/ ./
RUN npm run build

FROM golang:1.26-trixie AS api
WORKDIR /app
COPY go.mod go.sum ./
RUN go mod download
COPY internal/ ./internal/
COPY cmd/ ./cmd/
RUN --mount=type=cache,target=/root/.cache/go-build CGO_ENABLED=1 go build -trimpath -ldflags="-s -w" -o /kavita ./cmd/kavita

FROM debian:trixie-slim AS runtime
RUN apt-get update && apt-get install -y --no-install-recommends poppler-utils ca-certificates curl && rm -rf /var/lib/apt/lists/*
WORKDIR /app
ENV KAVITA_WEB=/app/web KAVITA_DATA=/data KAVITA_ADDR=:8080
EXPOSE 8080
HEALTHCHECK --interval=30s --timeout=5s --start-period=30s CMD curl -fsS http://localhost:8080/api/health || exit 1
COPY --from=api /kavita /app/kavita
ENTRYPOINT ["/app/kavita"]

FROM runtime
COPY --from=ui /app/dist /app/web
