# Versions
ARG NODE_VERSION=24
ARG GO_VERSION=1.27
ARG ALPINE_VERSION=3.23

# =================================================================
# Stage 1: Frontend assets
# =================================================================
FROM node:${NODE_VERSION}-alpine AS assets

WORKDIR /app

COPY package.json package-lock.json ./
RUN npm ci --no-audit --no-fund

COPY . .
RUN npm run build

# =================================================================
# Stage 2: Go binary
# =================================================================
FROM golang:${GO_VERSION}-alpine AS build

WORKDIR /src

COPY go.mod go.sum ./
RUN go mod download

COPY . .

# The views and migrations are embedded in the binary, the assets and the
# storage directories stay next to it.
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/app .

# =================================================================
# Stage 3: Runtime
# =================================================================
FROM alpine:${ALPINE_VERSION}

RUN apk add --no-cache ca-certificates tzdata openssh-client \
    && addgroup -g 10000 app \
    && adduser -D -u 10000 -G app app

WORKDIR /app

COPY --from=build --chown=app:app /out/app ./app
COPY --from=assets --chown=app:app /app/public ./public
COPY --from=assets --chown=app:app /app/storage ./storage

RUN mkdir -p storage/framework/cache storage/framework/sessions storage/framework/views storage/logs \
    && chown -R app:app storage

# The server listens on 127.0.0.1 by default, a container must accept
# connections from outside.
ENV APP_ENV=production \
    APP_DEBUG=false \
    SERVER_HOST=0.0.0.0 \
    SERVER_PORT=8000

USER app

EXPOSE 8000

HEALTHCHECK --interval=30s --timeout=5s --start-period=10s --retries=3 \
    CMD wget -q -O /dev/null http://127.0.0.1:8000/up || exit 1

CMD ["./app"]
