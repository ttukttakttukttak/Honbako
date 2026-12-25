# syntax=docker/dockerfile:1

FROM golang:1.27-alpine AS builder

RUN apk add --no-cache gcc musl-dev

WORKDIR /src

COPY go.mod go.sum ./
COPY cmd ./cmd
COPY internal ./internal

RUN --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=1 go mod tidy && \
    CGO_ENABLED=1 go build -ldflags="-s -w" -o /out/honbako ./cmd/server

FROM alpine:3.25

RUN apk add --no-cache ca-certificates tzdata wget

ENV TZ=Asia/Seoul \
    GOMEMLIMIT=128MiB \
    GOGC=50

WORKDIR /app

COPY --from=builder /out/honbako /app/honbako
COPY app/static /app/app/static
COPY app/data/tags_ko.json /app/app/data/tags_ko.json

EXPOSE 8000

CMD ["/app/honbako"]
