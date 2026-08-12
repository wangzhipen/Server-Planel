FROM node:20-bookworm-slim

ENV NODE_ENV=production \
    PORT=3000 \
    BIND_HOST=0.0.0.0 \
    PANEL_UPLOAD_DIR=/var/lib/server-panel/uploads \
    PANEL_LOG_DIR=/var/log/server-panel \
    PANEL_DATA_DIR=/var/lib/server-panel/data \
    PANEL_DB_PATH=/var/lib/server-panel/data/panel.db

WORKDIR /opt/server-panel

RUN groupadd --system server-panel \
    && useradd --system --gid server-panel --home-dir /opt/server-panel --shell /usr/sbin/nologin server-panel \
    && mkdir -p /var/lib/server-panel/uploads /var/lib/server-panel/data /var/log/server-panel /etc/server-panel \
    && chown -R server-panel:server-panel /var/lib/server-panel /var/log/server-panel /etc/server-panel

COPY server/package.json server/package-lock.json ./server/
RUN cd server && npm ci --omit=dev && node -e "require('sqlite3')"

COPY --chown=server-panel:server-panel . .

USER server-panel
EXPOSE 3000 3443

CMD ["node", "server/server.js"]
