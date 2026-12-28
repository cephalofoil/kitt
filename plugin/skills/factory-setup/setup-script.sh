#!/bin/bash
# kitt: [cloud] install of (owner/repo), from its kitt.toml. Paste this as the setup
# script of the project's own cloud environment. The environment keeps what it leaves on
# the disk when it is done within about five minutes. A failure never stops a session:
# without the list in /opt/kitt/installed a run installs by itself, only slower.
mkdir -p /opt/kitt
rm -f /opt/kitt/installed
cat > /opt/kitt/lines <<'KITT_INSTALL'
(the lines of [cloud] install, one per row, unchanged)
KITT_INSTALL

# Nothing says that Docker's daemon runs here.
if command -v dockerd >/dev/null && ! docker info >/dev/null 2>&1; then
  dockerd >/opt/kitt/dockerd.log 2>&1 &
  daemon=$!
  for _ in $(seq 30); do docker info >/dev/null 2>&1 && break; sleep 1; done
fi

ok=1
while IFS= read -r line <&3; do
  echo "kitt install: $line"
  sh -c "$line" </dev/null 3<&- || { echo "kitt install failed: $line"; ok=0; break; }
done 3</opt/kitt/lines
[ "$ok" = 1 ] && mv /opt/kitt/lines /opt/kitt/installed
# The disk is saved when this ends: the daemon has to be done with it.
[ -n "$daemon" ] && kill "$daemon" 2>/dev/null && wait "$daemon"
exit 0
