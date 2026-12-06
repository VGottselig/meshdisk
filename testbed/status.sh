#!/usr/bin/env bash
# Group status from a node's point of view (default: anna) + contents of the replica folders.
cd "$(dirname "$0")"
n=${1:-anna}
docker compose exec -T "$n" meshdisk status </dev/null
echo "--- held replicas (encrypted) ---"
for i in anna bernd carla dora; do
  printf '%-6s ' "$i"
  docker compose exec -T "$i" sh -c 'ls /data/hold 2>/dev/null | tr "\n" " "' </dev/null || true
  echo
done
