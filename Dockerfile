
# ==========================================
# Stage 1: Build Frontend
# ==========================================
FROM node:24-alpine AS frontend-builder

WORKDIR /app/frontend

RUN corepack enable && corepack prepare pnpm@10.33.4 --activate

COPY frontend/package.json frontend/pnpm-lock.yaml ./

RUN pnpm install --frozen-lockfile

COPY frontend/ ./

RUN pnpm run build


# ==========================================
# Stage 2: Build Backend
# ==========================================
FROM --platform=$BUILDPLATFORM golang:1.26.6-alpine AS backend-builder

WORKDIR /src

ARG TARGETOS
ARG TARGETARCH
ARG VERSION=dev
ARG GIT_COMMIT=unknown

COPY go.mod go.sum ./

RUN go mod download

COPY . .

# Copy frontend build output
COPY --from=frontend-builder /app/frontend/dist ./frontend/dist

# Compile Go application
RUN CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} \
    go build \
    -ldflags="-s -w -X github.com/B3llo/the-filebrowser/version.Version=${VERSION} -X github.com/B3llo/the-filebrowser/version.CommitSHA=${GIT_COMMIT}" \
    -o /out/filebrowser .


# ==========================================
# Stage 3: Fetch Runtime Dependencies
# ==========================================
FROM mwader/static-ffmpeg:8.1.2-amd64 AS ffmpeg-amd64
FROM mwader/static-ffmpeg:8.1.2-arm64 AS ffmpeg-arm64

FROM alpine:3.23 AS fetcher

ARG TARGETARCH
ARG TARGETVARIANT

RUN apk update && \
    apk --no-cache add ca-certificates mailcap tini-static && \
    wget -O /JSON.sh https://raw.githubusercontent.com/dominictarr/JSON.sh/0d5e5c77365f63809bf6e77ef44a1f34b0e05840/JSON.sh

COPY --from=ffmpeg-amd64 /ffmpeg /ffmpeg-amd64
COPY --from=ffmpeg-arm64 /ffmpeg /ffmpeg-arm64

RUN set -eu; \
    mkdir -p /usr/local/bin; \
    case "$TARGETARCH-$TARGETVARIANT" in \
        "amd64-") cp /ffmpeg-amd64 /usr/local/bin/ffmpeg ;; \
        "arm64-") cp /ffmpeg-arm64 /usr/local/bin/ffmpeg ;; \
        *) echo "no static ffmpeg build for $TARGETARCH-$TARGETVARIANT, skipping" && touch /usr/local/bin/ffmpeg ;; \
    esac; \
    rm -f /ffmpeg-amd64 /ffmpeg-arm64; \
    chmod +x /usr/local/bin/ffmpeg


# ==========================================
# Stage 4: Final Runtime Image
# ==========================================
FROM busybox:1.37.0-musl

ENV UID=1000
ENV GID=1000
ENV FB_FFMPEG_PATH=/usr/local/bin/ffmpeg

RUN addgroup -g "$GID" user && \
    adduser -D -u "$UID" -G user user && \
    (addgroup -g 33 www-data 2>/dev/null || true) && \
    (adduser -D -u 33 -G www-data www-data 2>/dev/null || true)

COPY --from=backend-builder --chown=user:user /out/filebrowser /bin/filebrowser

COPY --chown=root:root docker/common/ /
COPY --chown=root:root docker/alpine/ /

RUN chmod 755 /init.sh /healthcheck.sh

COPY --from=fetcher /sbin/tini-static /bin/tini
COPY --from=fetcher /usr/local/bin/ffmpeg /usr/local/bin/ffmpeg
COPY --from=fetcher /JSON.sh /JSON.sh
COPY --from=fetcher /etc/ca-certificates.conf /etc/ca-certificates.conf
COPY --from=fetcher /etc/ca-certificates /etc/ca-certificates
COPY --from=fetcher /etc/mime.types /etc/mime.types
COPY --from=fetcher /etc/ssl /etc/ssl

RUN mkdir -p /config /database /srv && \
    chown -R user:user /config /database /srv && \
    chmod +x /healthcheck.sh

HEALTHCHECK --start-period=2s --interval=5s --timeout=3s CMD /healthcheck.sh

USER root

VOLUME /srv /config /database

EXPOSE 80

ENTRYPOINT ["tini", "--", "/init.sh"]

