# Parameterized multi-stage build: docker build --build-arg SERVICE=user-service .
FROM golang:1.23-alpine AS build
ARG SERVICE
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" \
    -o /out/service ./cmd/${SERVICE}

FROM alpine:3.20
RUN apk add --no-cache ca-certificates wget \
 && addgroup -S app && adduser -S app -G app
WORKDIR /app
COPY --from=build /out/service /app/service
COPY db/migrations /app/db/migrations
USER app
ENV MIGRATIONS_DIR=/app/db/migrations
ENTRYPOINT ["/app/service"]
