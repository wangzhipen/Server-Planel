FROM golang:1.26-bookworm AS build

WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd ./cmd
COPY internal ./internal
COPY css ./css
COPY web/static ./web/static
RUN CGO_ENABLED=0 go build -trimpath -ldflags='-s -w' -o /out/server-panel-v4 ./cmd/panel
RUN CGO_ENABLED=0 go build -trimpath -ldflags='-s -w' -o /out/panelctl ./cmd/panelctl

FROM debian:bookworm-slim

ENV PANEL_V4_ENV=production \
    PANEL_V4_ALLOW_HTTP=1 \
    PANEL_V4_BIND=0.0.0.0:3000 \
    PANEL_V4_STATIC_DIR=/opt/server-panel/web/static \
    PANEL_V4_LEGACY_UI_DIR=/opt/server-panel \
    PANEL_V4_DB_PATH=/var/lib/server-panel/data/v4-panel.db

WORKDIR /opt/server-panel

RUN apt-get update \
    && apt-get install --no-install-recommends -y ca-certificates wget \
    && groupadd --system server-panel \
    && useradd --system --gid server-panel --home-dir /opt/server-panel --shell /usr/sbin/nologin server-panel \
    && mkdir -p /var/lib/server-panel/uploads /var/lib/server-panel/data /var/log/server-panel /etc/server-panel \
    && chown -R server-panel:server-panel /var/lib/server-panel /var/log/server-panel /etc/server-panel

COPY --from=build /out/server-panel-v4 /opt/server-panel/server-panel-v4
COPY --from=build /out/panelctl /opt/server-panel/panelctl
COPY --from=build --chown=server-panel:server-panel /src/css /opt/server-panel/css
COPY --from=build --chown=server-panel:server-panel /src/web/static /opt/server-panel/web/static
RUN chown server-panel:server-panel /opt/server-panel/server-panel-v4 /opt/server-panel/panelctl

USER server-panel
EXPOSE 3000

CMD ["/opt/server-panel/server-panel-v4"]
