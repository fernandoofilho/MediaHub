#!/bin/sh
set -eu
mkdir -p /data/images/public /data/images/objects
chown mediahub:mediahub /data /data/images /data/images/public /data/images/objects
chmod 0711 /data /data/images
chmod 0755 /data/images/public
chmod 0700 /data/images/objects
for f in /data/mediahub.db /data/mediahub.db-wal /data/mediahub.db-shm /data/staticbox.db /data/staticbox.db-wal /data/staticbox.db-shm; do
  if [ -f "$f" ]; then
    chown mediahub:mediahub "$f"
    chmod 0600 "$f"
  fi
done
if [ "$(id -u)" = "0" ]; then
  exec su-exec mediahub:mediahub /usr/local/bin/mediahub "$@"
fi
exec /usr/local/bin/mediahub "$@"