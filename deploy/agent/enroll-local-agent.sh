#!/bin/sh
# Installs the Agent for the panel's own server when the panel asks for it
# (see internal/panelhost). The request file is written by the unprivileged
# panel user, so every value is checked against a strict pattern and nothing
# in it is ever executed: only a loopback panel URL and simple identifiers.
set -eu
REQUEST=${1:-/var/lib/server-panel/local-agent/enroll.env}
[ -f "$REQUEST" ] || exit 0
value() { sed -n "s/^$1=//p" "$REQUEST" | head -n 1; }
PANEL_URL=$(value PANEL_URL); HOST_ID=$(value HOST_ID); AGENT_ID=$(value AGENT_ID); TOKEN=$(value TOKEN)
rm -f "$REQUEST"
echo "$PANEL_URL" | grep -Eq '^http://127\.0\.0\.1:[0-9]{2,5}$' || { echo "rejected: panel URL" >&2; exit 1; }
for v in "$HOST_ID" "$AGENT_ID" "$TOKEN"; do
  echo "$v" | grep -Eq '^[A-Za-z0-9_.-]{8,200}$' || { echo "rejected: identifier" >&2; exit 1; }
done
# Another panel's Agent already manages this machine: leave it alone.
if [ -f /etc/server-panel-agent/config.json ] && ! grep -q "\"$HOST_ID\"" /etc/server-panel-agent/config.json; then
  echo "an Agent for another host or panel is installed; not replacing it" >&2
  exit 0
fi
command -v curl >/dev/null 2>&1 || { echo "curl is required" >&2; exit 1; }
curl -fsS --retry 3 "$PANEL_URL/agent/linux/install.sh" -o /tmp/server-panel-local-agent-install.sh
TOKEN="$TOKEN" PANEL_URL="$PANEL_URL" HOST_ID="$HOST_ID" AGENT_ID="$AGENT_ID" sh /tmp/server-panel-local-agent-install.sh
rm -f /tmp/server-panel-local-agent-install.sh
echo "the panel host Agent is installed"
