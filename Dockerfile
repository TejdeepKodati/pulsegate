# Stage 1: Build React + Vite Control Plane
FROM node:20-alpine AS frontend-builder
WORKDIR /app/frontend
COPY frontend/package.json frontend/package-lock.json* ./
RUN npm ci
COPY frontend/ ./
RUN npm run build

# Stage 2: Build Go Gateway Engine
FROM golang:1.22-alpine AS go-builder
WORKDIR /app
COPY go.mod ./
COPY cmd/ ./cmd/
COPY internal/ ./internal/
COPY api/ ./api/
RUN CGO_ENABLED=0 GOOS=linux go build -ldflags="-s -w" -o /app/bin/pulsegate ./cmd/pulsegate

# Stage 3: Minimal Production Runtime
FROM alpine:3.20
RUN apk add --no-cache ca-certificates wget \
    && addgroup -S pulsegate \
    && adduser -S pulsegate -G pulsegate
WORKDIR /app
COPY --from=go-builder /app/bin/pulsegate /app/pulsegate
COPY --from=frontend-builder /app/frontend/dist /app/frontend/dist

ENV PORT=8081 \
    STATIC_DIR=/app/frontend/dist

EXPOSE 8081
USER pulsegate

HEALTHCHECK --interval=15s --timeout=3s --start-period=5s --retries=3 \
  CMD wget -qO- http://127.0.0.1:8081/health || exit 1

CMD ["/app/pulsegate"]
