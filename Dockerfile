FROM alpine:latest

# Create directories
WORKDIR /soft-serve
# Expose data volume
VOLUME /soft-serve

# Environment variables
ENV SOFT_SERVE_DATA_PATH "/soft-serve"
ENV SOFT_SERVE_INITIAL_ADMIN_KEYS ""
# workaround to prevent slowness in docker when running with a tty
ENV CI "1"

# Expose ports
# SSH
EXPOSE 23231/tcp
# HTTP
EXPOSE 23232/tcp
# Stats
EXPOSE 23233/tcp
# Git
EXPOSE 9418/tcp

# Set the default command. tini is PID 1, not soft: it reaps whatever is
# orphaned inside the container (git housekeeping, hook children), which a
# server running as PID 1 would leave behind as zombies.
ENTRYPOINT [ "/sbin/tini", "--", "/usr/local/bin/soft", "serve" ]

RUN apk update && apk add --update git bash openssh tini && rm -rf /var/cache/apk/*

COPY soft /usr/local/bin/soft
