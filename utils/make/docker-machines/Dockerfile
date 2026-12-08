# One machine of utils/make/docker-machines.sh: a static gad (CGO_ENABLED=0, built by the script) on a small Linux,
# with git for workspaces, socat as the proxy in front of gad serve, openssl for its certificate, and jq for the checks.
FROM alpine:3.22
RUN apk add --no-cache git socat openssl jq
COPY gad /usr/local/bin/gad
ENV HOME=/root
WORKDIR /root
CMD ["sleep", "infinity"]
