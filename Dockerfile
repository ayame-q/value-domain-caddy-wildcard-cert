FROM caddy:2.11.7-builder AS builder
COPY go.mod go.sum /src/valuedomain/
COPY provider.go dns.go /src/valuedomain/
RUN xcaddy build v2.11.7 \
    --with github.com/ayame-q/value-domain-caddy-wildcard-cert=/src/valuedomain \
    --output /usr/bin/caddy

FROM caddy:2.11.7
COPY --from=builder /usr/bin/caddy /usr/bin/caddy
