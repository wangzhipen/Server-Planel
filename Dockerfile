# The React bundle (web/static/react) is build output and not in git; build it
# here the way deploy/build-release.sh does.
FROM node:22-bookworm AS frontend

WORKDIR /src
COPY frontend/package.json frontend/package-lock.json ./frontend/
RUN cd frontend && npm ci --no-audit --no-fund
COPY frontend ./frontend
COPY docs/manual ./docs/manual
RUN cd frontend && VITE_APP_BASE_PATH=/app/ VITE_ASSET_BASE=/static/react/ npx vite build --outDir /src/web/static/react --emptyOutDir

FROM golang:1.26-bookworm AS build

WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd ./cmd
COPY internal ./internal
COPY contracts ./contracts
COPY deploy ./deploy
COPY docs/manual ./docs/manual
COPY web ./web
COPY --from=frontend /src/web/static/react ./web/static/react
# The manifest records the hash of the bundle built above.
RUN go run ./cmd/manifestgen
RUN CGO_ENABLED=0 go build -trimpath -ldflags='-s -w' -o /out/server-panel-v4 ./cmd/panel
RUN CGO_ENABLED=0 go build -trimpath -ldflags='-s -w' -o /out/panelctl ./cmd/panelctl
RUN CGO_ENABLED=0 go build -trimpath -ldflags='-s -w' -o /out/panel-migrate ./cmd/panel-migrate

FROM debian:bookworm-slim

ENV PANEL_V4_BIND=0.0.0.0:3000 \
    PANEL_V4_STATIC_DIR=/opt/server-panel/web/static \
    PANEL_V4_ASSETS_MODE=filesystem

WORKDIR /opt/server-panel

RUN apt-get update \
    && apt-get install --no-install-recommends -y ca-certificates wget \
    && rm -rf /var/lib/apt/lists/* \
    && groupadd --system server-panel \
    && useradd --system --gid server-panel --home-dir /opt/server-panel --shell /usr/sbin/nologin server-panel \
    && mkdir -p /var/lib/server-panel/uploads /var/lib/server-panel/data /var/log/server-panel /etc/server-panel \
    && chown -R server-panel:server-panel /var/lib/server-panel /var/log/server-panel /etc/server-panel

COPY --from=build /out/server-panel-v4 /opt/server-panel/server-panel-v4
COPY --from=build /out/panelctl /opt/server-panel/panelctl
COPY --from=build /out/panel-migrate /opt/server-panel/panel-migrate
# The schema panel-migrate applies before each start (fresh or upgraded).
COPY --from=build /src/internal/migration/postgres_schema.sql /opt/server-panel/internal/migration/postgres_schema.sql
COPY --from=build --chown=server-panel:server-panel /src/web/static /opt/server-panel/web/static
RUN chown server-panel:server-panel /opt/server-panel/server-panel-v4 /opt/server-panel/panelctl /opt/server-panel/panel-migrate

USER server-panel
EXPOSE 3000

CMD ["/opt/server-panel/server-panel-v4"]
