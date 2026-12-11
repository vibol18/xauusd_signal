# ---- build -----------------------------------------------------------------
FROM golang:1.27-alpine AS builder
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/xau-server ./cmd/server

# ---- runtime ---------------------------------------------------------------
FROM alpine:3.21
RUN apk add --no-cache ca-certificates tzdata wget && adduser -D -u 10001 xau
WORKDIR /app
COPY --from=builder /out/xau-server /usr/local/bin/xau-server
COPY --from=builder /src/internal/migrations/001_init.sql /app/migrations/001_init.sql
COPY --from=builder /src/config/economic_events.json /app/config/economic_events.json
USER xau
EXPOSE 8080
ENTRYPOINT ["/usr/local/bin/xau-server"]
