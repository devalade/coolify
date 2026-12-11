FROM coolify-go:dev
# openssh-client: the Go transfer code shells out to ssh. A uid 1000 user matches www-data of the PHP container,
# so key, mux and known_hosts files stay shared. The dev image has no ssh client.
RUN apk add --no-cache openssh-client  && adduser -D -u 1000 app  && chown -R 1000:1000 /src  && mkdir -p /var/www/html/storage/app /tmp/gocache && chown -R 1000:1000 /var/www/html /tmp/gocache
ENV GOCACHE=/tmp/gocache HOME=/home/app
USER 1000:1000
