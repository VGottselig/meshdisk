#!/usr/bin/env bash
# Nightly reset: everything is deleted and set up anew – new group, new device IDs (with the old
# IDs, yesterday's visitors would reconnect and bring their old group folder back).
set -euo pipefail
cd "$(dirname "$0")"
docker compose down -v
# the containers create files as user 1000 in data/ (e.g. Syncthing's .stfolder) – delete with
# a container, the host user may not own them
docker run --rm -v "$PWD":/w alpine sh -c 'rm -rf /w/data'
exec ./up.sh
