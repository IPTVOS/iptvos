# The image of the local CI (scripts/ci-local.sh, K-226): Linux with every
# tool the checks need, so they run on the Mac mini as they ran on GitHub.
# Postgres 18 and Redis for the panel's database and smoke tests, Go and Node
# copied from their images, FFmpeg for the VOD tests, jq and shellcheck.
# A non-root user; the caches are named volumes mounted on its home.
#
# scripts/ci-local.sh builds it (tag iptv-os-ci) from the tested commit's copy
# of this file whenever the file changed; by hand:
#   docker build -t iptv-os-ci - < ci/Dockerfile
FROM golang:1.27 AS go
FROM node:22 AS node
FROM postgres:18
RUN apt-get update && apt-get install -y --no-install-recommends \
      jq shellcheck redis-server ffmpeg curl git openssl python3 gcc libc6-dev ca-certificates \
    && rm -rf /var/lib/apt/lists/*
COPY --from=go /usr/local/go /usr/local/go
COPY --from=node /usr/local/bin/node /usr/local/bin/node
COPY --from=node /usr/local/lib/node_modules /usr/local/lib/node_modules
RUN ln -s ../lib/node_modules/npm/bin/npm-cli.js /usr/local/bin/npm \
 && ln -s ../lib/node_modules/npm/bin/npx-cli.js /usr/local/bin/npx
ENV PATH=/usr/local/go/bin:/usr/lib/postgresql/18/bin:$PATH \
    PG_BIN=/usr/lib/postgresql/18/bin
RUN useradd -m -u 1000 ci \
 && install -d -o ci -g ci /home/ci/.cache /home/ci/go /home/ci/.npm /home/ci/thirdparty
USER ci
WORKDIR /home/ci
