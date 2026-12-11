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

# The PHP image runs as 9999. The Go services mount the same /data/coolify
# directories (ssh keys, backups), so they must read and write them as the
# same user.
ARG USER_ID=9999
RUN apk add --no-cache ca-certificates tzdata openssh-client \
    && addgroup -g ${USER_ID} app \
    && adduser -D -u ${USER_ID} -G app app \
    && mkdir -p /var/www \
    && ln -s /app /var/www/html

WORKDIR /app

COPY --from=build --chown=app:app /out/app ./app
COPY --from=assets --chown=app:app /app/public ./public
COPY --from=assets --chown=app:app /app/storage ./storage

RUN mkdir -p storage/framework/cache storage/framework/sessions storage/framework/views storage/logs \
    && mkdir -p storage/app/ssh storage/app/applications storage/app/databases storage/app/services storage/app/backups storage/app/images storage/app/chunks storage/app/upload \
    && chown -R app:app storage

# J-10: one image runs the web (the default CMD), the queue workers and the
# scheduler; go/deploy/docker-compose.go.yml sets the command of each service
# and mounts one volume on /app/storage. /var/www/html above points at /app, as
# the internal/ssh defaults name the PHP path.
#
# The server listens on 127.0.0.1 by default, a container must accept
# connections from outside.
ENV APP_ENV=production \
    APP_DEBUG=false \
    SERVER_HOST=0.0.0.0 \
    SERVER_PORT=8000

USER app

EXPOSE 8000

# Only the web process answers HTTP. The worker and scheduler services replace
# this with workers:health in the compose file.
HEALTHCHECK --interval=30s --timeout=5s --start-period=10s --retries=3 \
    CMD wget -q -O /dev/null http://127.0.0.1:8000/up || exit 1

CMD ["./app"]
