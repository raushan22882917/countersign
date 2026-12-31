#!/bin/sh
# Saves the database once a day and keeps the newest 14 copies. A copy counts
# only after it has been read back. Runs inside the countersign-backup container.
set -u
umask 077
rm -f /backups/*.part
while :; do
  if [ -z "$(find /backups -name 'worlo-*.dump' -mmin -1200)" ]; then
    f=/backups/worlo-$(date -u +%Y%m%d-%H%M%S).dump
    if pg_dump -Fc -f "$f.part" && pg_restore -l "$f.part" >/dev/null; then
      mv "$f.part" "$f" && echo "saved $f"
      ls -1 /backups/worlo-*.dump | sort -r | tail -n +15 | while read -r old; do rm -f "$old"; done
    else
      rm -f "$f.part"; echo "backup failed" >&2
    fi
  fi
  sleep 1800
done
