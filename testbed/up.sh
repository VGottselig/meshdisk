#!/usr/bin/env bash
# Builds the demo, connects the participants via the normal join procedure
# (join on the new device, invite at the founder) and creates sample data.
# anna stays unconfigured: opening her web UI starts the setup wizard,
# bernd/carla/dora back up Documents hourly in the archive and Photos in real-time.
set -euo pipefail
cd "$(dirname "$0")"

# sample data on the host (mounted read-only under /sources)
for n in anna bernd carla dora dora-pc; do
  for d in Documents Photos/2025 Photos/2026 Music; do mkdir -p "demo/$n/$d"; done
  [ -f "demo/$n/Documents/note.txt" ] || {
    echo "Note from $n" > "demo/$n/Documents/note.txt"
    head -c 800000 /dev/urandom > "demo/$n/Photos/2026/image1.jpg"
    head -c 600000 /dev/urandom > "demo/$n/Photos/2025/image2.jpg"
    head -c 400000 /dev/urandom > "demo/$n/Music/song.mp3"
  }
done
chmod -R a+rX demo
mkdir -p restore/anna restore/bernd restore/carla restore/dora restore/dora-pc restore/dora-pc-new && chmod -R 777 restore

docker compose up -d --build

idof() {
  for _ in $(seq 1 60); do
    if id=$(docker compose exec -T "$1" meshdisk id 2>/dev/null </dev/null); then
      echo "$id"; return
    fi
    sleep 2
  done
  echo "Syncthing in $1 does not respond" >&2; exit 1
}

ID1=$(idof anna)
echo "Founder anna: $ID1"
# anna: 1 GB as a suggestion for the wizard (second storage location hold2 is mounted)
curl -fsS -X POST -H 'Content-Type: application/json' http://127.0.0.1:18081/api/settings   -d '{"storages":[{"path":"/data/hold","offered_gb":1},{"path":"/data/hold2","offered_gb":0}]}' >/dev/null
port=18082
for n in bernd carla dora; do
  ID=$(idof $n)
  echo "Joining $n: $ID"
  docker compose exec -T "$n" meshdisk join "$ID1" tcp://anna:22000 </dev/null
  docker compose exec -T anna meshdisk invite "$ID" "$n" "tcp://$n:22000" </dev/null
  # dora is the "home server" (24/7), bernd and carla only run occasionally
  avail=irregular; [ "$n" = dora ] && avail=always
  curl -fsS -X POST -H 'Content-Type: application/json' "http://127.0.0.1:$port/api/settings" \
    -d '{"sources":[{"path":"/sources/Documents","copies":2,"mode":"archive"},{"path":"/sources/Photos","copies":3,"mode":"realtime"}],"schedule":"hourly","every_hours":1,"keep_days":30,"availability":"'$avail'","storages":[{"path":"/data/hold","offered_gb":1}]}' >/dev/null
  for ep in confirm-recovery setup/finish backup-now; do
    curl -fsS -X POST -H 'Content-Type: application/json' "http://127.0.0.1:$port/api/$ep" -d '{}' >/dev/null
  done
  port=$((port + 1))
done
# dora-pc: another device in dora's account. Invited by dora herself, takes over dora's
# recovery key, only backs up (0 GB provided) and runs occasionally.
ID=$(idof dora-pc)
echo "Second device dora-pc: $ID"
docker compose exec -T dora-pc meshdisk join "$(idof dora)" tcp://dora:22000 </dev/null
docker compose exec -T dora meshdisk invite "$ID" dora-pc tcp://dora-pc:22000 </dev/null
KEY=$(curl -fsS http://127.0.0.1:18084/api/secret | python3 -c 'import json,sys; print(json.load(sys.stdin)["recovery_key"])')
api() { curl -fsS -X POST -H 'Content-Type: application/json' "http://127.0.0.1:18085/api/$1" -d "$2" >/dev/null; }
api recovery-key "{\"key\":\"$KEY\"}"
api settings '{"sources":[{"path":"/sources/Documents","copies":2,"mode":"archive"},{"path":"/sources/Photos","copies":2,"mode":"realtime"}],"schedule":"hourly","every_hours":1,"keep_days":30,"availability":"irregular","storages":[{"path":"/data/hold","offered_gb":0}]}'
for ep in confirm-recovery setup/finish backup-now; do api $ep '{}'; done

# so there is something to restore: change one file and delete one at bernd,
# then a second backup
sleep 15
echo "Note from bernd - second version" > demo/bernd/Documents/note.txt
echo "Draft" > demo/bernd/Documents/draft.txt
curl -fsS -X POST -H 'Content-Type: application/json' http://127.0.0.1:18082/api/backup-now -d '{}' >/dev/null
sleep 15
rm -f demo/bernd/Documents/draft.txt
echo "Note from bernd - third version" > demo/bernd/Documents/note.txt
curl -fsS -X POST -H 'Content-Type: application/json' http://127.0.0.1:18082/api/backup-now -d '{}' >/dev/null
echo "Done. Web UIs: http://<host>:18081 (anna) … 18084 (dora), 18085 (dora-pc)"
