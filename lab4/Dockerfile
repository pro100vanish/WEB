# --- стадия сборки ---
FROM golang:1.24-alpine AS build
WORKDIR /src

# Сначала зависимости: этот слой кэшируется, пока go.mod/go.sum не меняются.
COPY go.mod go.sum* ./
RUN go mod download

COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/server ./cmd/server

# --- финальный минимальный образ ---
FROM alpine:3.20
RUN adduser -D -u 10001 app
USER app
COPY --from=build /out/server /server

EXPOSE 8080
HEALTHCHECK --interval=10s --timeout=3s --retries=3 \
  CMD wget -qO- http://127.0.0.1:8080/health || exit 1

ENTRYPOINT ["/server"]
