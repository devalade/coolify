# The development image of the Go application, used by scripts/dev.
#
# The checkout is mounted at /src, and air rebuilds and restarts the server
# when a Go file changes. The Vite dev server runs in its own container and
# writes public/hot into the same mount.
ARG GO_VERSION=1.27
FROM golang:${GO_VERSION}-alpine

# Git is needed by some module downloads, curl by the healthcheck, and
# openssh-client by the SSH transport, which shells out to ssh.
RUN apk add --no-cache ca-certificates curl git tzdata openssh-client

# The same reloader version as `npm run dev` in package.json.
RUN go install github.com/air-verse/air@v1.67.4

WORKDIR /src

# Keep the module cache in the image, so a container start does not download
# every dependency again.
COPY go.mod go.sum ./
RUN go mod download

COPY . .

ENV APP_ENV=local \
    SERVER_HOST=0.0.0.0 \
    SERVER_PORT=8080

EXPOSE 8080

# air writes its binary outside the mounted checkout, so the host tree stays
# free of build output.
CMD ["air", "-tmp_dir", "/tmp/go-air", "-build.cmd", "go build -o /tmp/go-air/main .", "-build.entrypoint", "/tmp/go-air/main"]
