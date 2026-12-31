#!/usr/bin/env bash
# Builds locally and deploys to one server. Run from anywhere:
#   deploy/deploy.sh root@SERVER DASHBOARD_HOST APPROVER_HOST [EDGE_NETWORK]
# It never touches the reverse proxy; see deploy/README.md for that step.
set -euo pipefail
target=$1 dashboard=$2 approver=$3 edge=${4:-digitalocean_internal}
cd "$(dirname "$0")/.."
# Give up on a connection that stops answering instead of waiting for ever.
ssh=(ssh -o ConnectTimeout=15 -o ServerAliveInterval=10 -o ServerAliveCountMax=6)
out=dist; rm -rf "$out"; mkdir -p "$out"
echo "building"
(pnpm --filter @countersign/approver build >/dev/null) &  p1=$!
(SITE_ORIGIN="https://$dashboard" NEXT_TELEMETRY_DISABLED=1 pnpm --filter @countersign/dashboard build >/dev/null) & p2=$!
(CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags="-s -w" -o "$out/" ./services/...) & p3=$!
for os in darwin linux; do for arch in arm64 amd64; do
  CGO_ENABLED=0 GOOS=$os GOARCH=$arch go build -trimpath -ldflags="-s -w" -o "$out/downloads/countersign-$os-$arch" ./services/cli
done; done & p4=$!
# The same executor, for people to run on their own computer, where their keys stay.
for os in darwin linux; do for arch in arm64 amd64; do
  CGO_ENABLED=0 GOOS=$os GOARCH=$arch go build -trimpath -ldflags="-s -w" -o "$out/downloads/worlo-keys-$os-$arch" ./services/executor
done; done & p5=$!
wait $p1; wait $p2; wait $p3; wait $p4; wait $p5
(cd "$out/downloads" && shasum -a 256 countersign-* worlo-keys-* > SHA256SUMS && chmod 644 ./*)
mv "$out/cli" "$out/countersign"
cp -R policies "$out/policies"; cp -R apps/dashboard/out "$out/dashboard"; mv "$out/downloads" "$out/dashboard/downloads"; cp -R apps/approver/out "$out/approver"
cp deploy/Dockerfile deploy/compose.yml deploy/connect.sh deploy/backup.sh "$out/"
echo "copying"
"${ssh[@]}" "$target" 'mkdir -p -m 700 /opt/countersign'
rsync -e "${ssh[*]}" -az --delete --exclude .env --exclude 'executor-data' --exclude 'executor-config' --exclude backups --exclude demo.sh --exclude agent.token "$out/" "$target:/opt/countersign/"
echo "starting"
"${ssh[@]}" "$target" bash -s -- "$dashboard" "$approver" "$edge" <<'R'
set -euo pipefail
cd /opt/countersign; umask 077
chown root:root . && chmod 700 .
find . -mindepth 1 -maxdepth 1 ! -name executor-data ! -name executor-config -exec chown -R root:root {} +
if [ ! -f .env ]; then
  printf 'POSTGRES_PASSWORD=%s\nDASHBOARD_HOST=%s\nAPPROVER_HOST=%s\nEDGE_NETWORK=%s\n' "$(openssl rand -hex 24)" "$1" "$2" "$3" > .env
fi
install -d -o 65532 -g 65532 -m 700 executor-data executor-config
install -d -o root -g root -m 700 backups
docker compose build -q
docker compose up -d --wait countersign-db
docker compose up -d countersign-control countersign-pages
if [ ! -f executor-config/executor.json ]; then
  pub=$(docker compose run --rm --no-deps -T countersign-executor identity </dev/null)
  org=$(docker compose exec -T countersign-control /control executor-add --name "Sandbox executor" --public-key "$pub" </dev/null | sed -n 's/^org: //p')
  cat > executor-config/executor.json <<J
{
  "control_url": "http://countersign-control:8080",
  "org": "$org",
  "approver": {"origin": "https://$2", "rp_id": "$2"},
  "rules": {
    "demo.database.delete": {"min_approvals": 1, "groups": ["approvers"]},
    "demo.service.deploy": {"min_approvals": 1, "groups": ["approvers"]}
  },
  "accounts": {"sandbox:demo": {"provider": "sandbox"}}
}
J
  chown 65532:65532 executor-config/executor.json
fi
docker compose up -d
sleep 3
docker compose ps --format 'table {{.Service}}\t{{.Status}}'
R
