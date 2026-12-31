#!/usr/bin/env bash
# Connects a real system. Run on the server, in a terminal:
#   ./connect.sh github OWNER/REPO     one repository, with a fine-grained key
#   ./connect.sh aws ACCOUNT_ID        one AWS account, with an access key
#   ./connect.sh digitalocean|vercel|railway|render|heroku|terraform|
#                slackworkspace|notion|hubspot NAME
#   ./connect.sh supabase NAME PROJECT_ID
#   ./connect.sh cloudflare NAME ZONE_ID
#   ./connect.sh gitlab NAME PROJECT_ID
#   ./connect.sh netlify NAME SITE_ID
#   ./connect.sh salesforce NAME ACME.my.salesforce.com
#   ./connect.sh okta NAME ACME.okta.com
#   ./connect.sh razorpay NAME
#   ./connect.sh paypal NAME sandbox|live
#   ./connect.sh entra TENANT APP
#   ./connect.sh googleworkspace NAME ADMIN_EMAIL < KEYFILE.json
#   ./connect.sh googlecloud|firebase PROJECT < KEYFILE.json
#   ./connect.sh azure SUBSCRIPTION TENANT APP
#   ./connect.sh stripe|postgres|mysql|mongodb NAME
#   ./connect.sh kubernetes NAME < KEY.json
#   ./connect.sh slack                 a message for each new request
#   ./connect.sh list
#   ./connect.sh remove NAME           a name from "list"
# Keys are typed hidden, tested, and saved only where they are used. If a test
# fails, the old settings are put back.
set -euo pipefail
cd "${COUNTERSIGN_DIR:-/opt/countersign}"; umask 077
github=${GITHUB_API:-https://api.github.com} slack=${SLACK_API:-https://hooks.slack.com}
conf=executor-config/executor.json
tmp=$(mktemp -d); trap 'rm -rf "${tmp:?}"' EXIT
stop() { echo "$1 Nothing was changed." >&2; exit 1; }
usage() { sed -n '3,23p' "$0" | sed 's/^#   //'; exit 2; }
ask() { printf '%s (it stays hidden): ' "$1" >&2; read -rs REPLY || true; echo >&2; REPLY=$(tr -d '[:space:]' <<<"$REPLY"); }
know() { # sets $rules to the approval rules provider $1 starts with
  rules=$(docker compose run --rm --no-deps -T countersign-executor rules "$1" </dev/null 2>/dev/null) && jq -e 'length > 0' >/dev/null 2>&1 <<<"$rules" || stop "The executor does not know $1. Update it first."
}
# Rules you already changed are kept.
add='.accounts[$a] = ({provider: $p, token_file: $f} + if $s == "" then {} else {scope: $s} end) | .rules = $rules + .rules'
place() { install -o 65532 -g 65532 -m 600 "$1" "executor-config/$2"; }
restart() { docker compose restart countersign-executor >/dev/null 2>&1 || true; }
online() { # waits until the control server has heard about account $1 (or that it is gone)
  local n
  for _ in $(seq 1 15); do
    n=$(docker compose exec -T countersign-db psql -U countersign -Atc "select count(*) from executors where (accounts ? '$1') = $2 and last_seen_at > now() - interval '20 seconds'" </dev/null || echo 0)
    [ "${n:-0}" -ge 1 ] 2>/dev/null && return 0
    sleep 2
  done
  return 1
}
service_key() { # reads a Google service account key file into $tmp/key
  head -c 20000 | jq -ce 'select(.type == "service_account" and (.private_key | type) == "string" and (.client_email | type) == "string")
    | {type, private_key_id, private_key, client_email}' > "$tmp/key" 2>/dev/null || stop "That is not a service account key file."
}
# connect ACCOUNT KEYFILE FILTER [jq arguments]: saves $tmp/key and the new settings, then tests them.
connect() {
  local account=$1 file=$2 filter=$3 out had=0; shift 3
  cp "$conf" "$tmp/old.json"
  if [ -f "executor-config/$file" ]; then cp "executor-config/$file" "$tmp/oldkey"; had=1; fi
  jq --arg a "$account" --arg f "/config/$file" "$@" "$filter" "$tmp/old.json" > "$tmp/new.json"
  place "$tmp/key" "$file"; place "$tmp/new.json" executor.json
  if out=$(docker compose run --rm --no-deps -T countersign-executor check "$account" </dev/null 2>&1); then
    restart
    if online "$account" true; then echo "Connected $account."; return 0; fi
    out="error: the executor did not accept the new settings"
  fi
  place "$tmp/old.json" executor.json
  if [ $had = 1 ]; then place "$tmp/oldkey" "$file"; else rm -f "executor-config/$file"; fi
  restart
  out=$(sed -n 's/^error: //p' <<<"$out" | tail -1)
  echo "Not connected: ${out:-the test could not run}. The old settings were put back." >&2; exit 1
}

case "${1:-}" in
github)
  repo=${2:-}
  [[ $repo =~ ^[A-Za-z0-9][A-Za-z0-9-]{0,38}/[A-Za-z0-9_-][A-Za-z0-9_.-]{0,99}$ ]] || usage
  ask "Paste the GitHub key for $repo"; key=$REPLY
  [[ $key =~ ^github_pat_[A-Za-z0-9_]+$ ]] || stop "Use a fine-grained key, which starts with github_pat_. Classic keys reach every repository you have."
  # The key goes to curl on standard input, so it never appears in the process list.
  get() { printf 'header = "Authorization: Bearer %s"\n' "$key" | curl -sS -m 20 -K - -D "$tmp/head" -o /dev/null -w '%{http_code}' "$github$1"; }
  code=$(get "/repos/$repo") || stop "GitHub could not be reached."
  [ "$code" = 200 ] || stop "GitHub answered $code for $repo. Check the key's repository access."
  expires=$(tr -d '\r' < "$tmp/head" | awk -F': ' 'tolower($1)=="github-authentication-token-expiration"{print $2}')
  [ -n "$expires" ] || stop "This key never expires. Create one with an expiry date."
  code=$(get "/repos/$repo/invitations") || stop "GitHub could not be reached." # needs Administration
  [ "$code" = 200 ] || stop "The key lacks the Administration permission (GitHub answered $code)."
  printf '%s\n' "$key" > "$tmp/key"
  connect "github:$repo" "github-$(tr 'A-Z/' 'a-z-' <<<"$repo").key" '.accounts[$a] = {provider: "github", token_file: $f, repositories: [$r]}
    | .rules["github.repository.add_admin"] //= {min_approvals: 1, groups: ["approvers"]}
    | .rules["github.branch_protection.remove"] //= {min_approvals: 2, groups: ["approvers"]}' --arg r "$repo"
  echo "The key expires $expires." ;;
aws)
  id=${2:-}
  [[ $id =~ ^[0-9]{12}$ ]] || usage
  ask "Paste the access key ID"; key=$REPLY
  [[ $key =~ ^AKIA[A-Z0-9]{12,28}$ ]] || stop "That is not an access key ID for a user, which starts with AKIA."
  ask "Paste the secret access key"
  [[ $REPLY =~ ^[A-Za-z0-9/+=]{30,80}$ ]] || stop "That is not a secret access key."
  printf '%s:%s\n' "$key" "$REPLY" > "$tmp/key"
  connect "aws:$id" "aws-$id.key" '.accounts[$a] = {provider: "aws", account_id: $i, credentials_file: $f}
    | .rules["aws.iam.attach_role_policy"] //= {min_approvals: 1, groups: ["approvers"]}
    | .rules["aws.s3.delete_bucket"] //= {min_approvals: 2, groups: ["approvers"]}
    | .rules["aws.rds.delete_db_instance"] //= {min_approvals: 2, groups: ["approvers"]}' --arg i "$id" ;;
digitalocean|vercel|railway|render|supabase|cloudflare|gitlab|netlify|heroku|terraform|slackworkspace|notion|hubspot|okta)
  provider=$1 name=${2:-} scope=${3:-}
  [[ $name =~ ^[a-z0-9][a-z0-9-]{0,39}$ ]] || usage
  case $provider in
    supabase) [[ $scope =~ ^[a-z]{20}$ ]] || usage ;;
    okta) [[ $scope =~ ^[a-z0-9][a-z0-9-]{0,62}\.(okta|okta-emea|oktapreview|okta-gov)\.com$ ]] || usage ;;
    gitlab) [[ $scope =~ ^[1-9][0-9]{0,14}$ ]] || usage ;;
    netlify) [[ $scope =~ ^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$ ]] || usage ;;
    cloudflare) [[ $scope =~ ^[0-9a-f]{32}$ ]] || usage ;;
    *) [ -z "$scope" ] || usage ;;
  esac
  ask "Paste the $provider key"; key=$REPLY
  [ "$provider" != slackworkspace ] || [[ $key == xoxb-* ]] || stop "Use the app's bot token, which starts with xoxb-."
  [[ $key =~ ^[A-Za-z0-9_.-]{20,}$ ]] || stop "That does not look like a key."
  know "$provider"
  printf '%s\n' "$key" > "$tmp/key"
  connect "$provider:$name" "$provider-$name.key" "$add" --arg p "$provider" --arg s "$scope" --argjson rules "$rules" ;;
googlecloud|firebase)
  provider=$1 project=${2:-}
  [[ $project =~ ^[a-z][a-z0-9-]{4,28}[a-z0-9]$ ]] || usage
  [ ! -t 0 ] || stop "Send the key file to this command, as the guide shows."
  service_key
  know "$provider"
  connect "$provider:$project" "$provider-$project.key" "$add" --arg p "$provider" --arg s "$project" --argjson rules "$rules" ;;
azure|entra)
  uuid='^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$'
  if [ "$1" = entra ]; then tenant=${2:-} app=${3:-}; else tenant=${3:-} app=${4:-}; [[ ${2:-} =~ $uuid ]] || usage; fi
  for id in "$tenant" "$app"; do [[ $id =~ $uuid ]] || usage; done
  ask "Paste the client secret (the password)"
  [[ $REPLY =~ ^[A-Za-z0-9~._-]{20,}$ ]] || stop "That does not look like a client secret."
  know "$1"
  printf '%s:%s:%s\n' "$tenant" "$app" "$REPLY" > "$tmp/key"
  if [ "$1" = entra ]; then connect "entra:$tenant" "entra-$tenant.key" "$add" --arg p entra --arg s "" --argjson rules "$rules"; exit 0; fi
  connect "azure:$2" "azure-$2.key" "$add" --arg p azure --arg s "$2" --argjson rules "$rules" ;;
razorpay|paypal)
  provider=$1 name=${2:-} scope=${3:-}
  [[ $name =~ ^[a-z0-9][a-z0-9-]{0,39}$ ]] || usage
  if [ "$provider" = paypal ]; then [[ $scope =~ ^(sandbox|live)$ ]] || usage; else [ -z "$scope" ] || usage; fi
  ask "Paste the ID (Razorpay: Key ID, PayPal: Client ID)"; key=$REPLY
  if [ "$provider" = razorpay ]; then [[ $key =~ ^rzp_(test|live)_[A-Za-z0-9]+$ ]] || stop "A Razorpay Key ID starts with rzp_test_ or rzp_live_."
  else [[ $key =~ ^[A-Za-z0-9_-]{20,200}$ ]] || stop "That does not look like a client ID."; fi
  ask "Paste the secret"
  [[ $REPLY =~ ^[A-Za-z0-9_-]{16,200}$ ]] || stop "That does not look like a secret."
  know "$provider"
  printf '%s:%s\n' "$key" "$REPLY" > "$tmp/key"
  connect "$provider:$name" "$provider-$name.key" "$add" --arg p "$provider" --arg s "$scope" --argjson rules "$rules" ;;
googleworkspace)
  name=${2:-} admin=${3:-}
  [[ $name =~ ^[a-z0-9][a-z0-9-]{0,39}$ && $admin =~ ^[a-z0-9._+-]{1,64}@[a-z0-9-]{1,63}(\.[a-z0-9-]{1,63}){1,5}$ ]] || usage
  [ ! -t 0 ] || stop "Send the key file to this command, as the guide shows."
  service_key
  know googleworkspace
  connect "googleworkspace:$name" "googleworkspace-$name.key" "$add" --arg p googleworkspace --arg s "$admin" --argjson rules "$rules" ;;
salesforce)
  name=${2:-} host=${3:-}
  [[ $name =~ ^[a-z0-9][a-z0-9-]{0,39}$ && $host =~ ^[a-z0-9][a-z0-9-]{0,62}(\.[a-z]{2,20})?\.my\.salesforce\.com$ ]] || usage
  ask "Paste the consumer key"; key=$REPLY
  [[ $key =~ ^[A-Za-z0-9._]{20,250}$ ]] || stop "That does not look like a consumer key."
  ask "Paste the consumer secret"
  [[ $REPLY =~ ^[A-Za-z0-9]{16,200}$ ]] || stop "That does not look like a consumer secret."
  know salesforce
  printf '%s:%s\n' "$key" "$REPLY" > "$tmp/key"
  connect "salesforce:$name" "salesforce-$name.key" "$add" --arg p salesforce --arg s "$host" --argjson rules "$rules" ;;
kubernetes)
  name=${2:-}
  [[ $name =~ ^[a-z0-9][a-z0-9-]{0,39}$ ]] || usage
  [ ! -t 0 ] || stop "Send the key to this command, as the guide shows."
  head -c 50000 | jq -ce 'select((.server | type) == "string" and (.server | startswith("https://")) and (.ca | type) == "string" and (.token | type) == "string" and .token != "") | {server, ca, token}' > "$tmp/key" 2>/dev/null || stop "That is not a cluster key. Its address must start with https://."
  know kubernetes
  connect "kubernetes:$name" "kubernetes-$name.key" "$add" --arg p kubernetes --arg s "" --argjson rules "$rules" ;;
stripe|postgres|mysql|mongodb)
  provider=$1 name=${2:-}
  [[ $name =~ ^[a-z0-9][a-z0-9-]{0,39}$ ]] || usage
  if [ "$provider" = stripe ]; then
    ask "Paste the Stripe key"
    [[ $REPLY =~ ^rk_(test|live)_[A-Za-z0-9_]{10,}$ ]] || stop "Use a restricted key, which starts with rk_. A key with full access can move all your money."
  else
    ask "Paste the database address"
    [[ $REPLY =~ ^(postgres|postgresql|mysql|mongodb|mongodb\+srv)://[^@]+@.+/.+$ ]] || stop "That is not a database address."
  fi
  know "$provider"
  printf '%s\n' "$REPLY" > "$tmp/key"
  connect "$provider:$name" "$provider-$name.key" "$add" --arg p "$provider" --arg s "" --argjson rules "$rules" ;;
slack)
  ask "Paste the Slack webhook address"; url=$REPLY
  [[ $url =~ ^https://hooks\.slack\.com(/services/[A-Za-z0-9/]+)$ ]] || stop "That is not a Slack webhook address."
  code=$(printf 'url = "%s"\n' "$slack${BASH_REMATCH[1]}" | curl -sS -m 20 -K - -o /dev/null -w '%{http_code}' -H 'Content-Type: application/json' -d '{"text":"Countersign is connected. New requests will appear here."}') || stop "Slack could not be reached."
  [ "$code" = 200 ] || stop "Slack answered $code."
  { grep -v '^SLACK_WEBHOOK_URL=' .env || true; printf 'SLACK_WEBHOOK_URL=%s\n' "$url"; } > "$tmp/env"
  install -m 600 "$tmp/env" .env
  docker compose up -d countersign-control >/dev/null 2>&1
  echo "Connected Slack. A test message is in your channel." ;;
list)
  jq -r '.accounts | keys[]' "$conf"
  grep -q '^SLACK_WEBHOOK_URL=.' .env && echo slack || true ;;
remove)
  name=${2:-}
  if [ "$name" = slack ]; then
    grep -v '^SLACK_WEBHOOK_URL=' .env > "$tmp/env" || true
    install -m 600 "$tmp/env" .env
    docker compose up -d countersign-control >/dev/null 2>&1
    echo "Removed Slack. Delete the webhook in Slack too."; exit 0
  fi
  jq -e --arg a "$name" '.accounts | has($a)' "$conf" >/dev/null || stop "There is no account named \"$name\"."
  file=$(jq -r --arg a "$name" '.accounts[$a] | .token_file // .credentials_file // empty' "$conf")
  jq --arg a "$name" 'del(.accounts[$a])' "$conf" > "$tmp/new.json"
  place "$tmp/new.json" executor.json
  case $file in /config/*.key) rm -f "executor-config/${file##*/}";; esac
  restart; online "$name" false || echo "The executor has not answered yet. Check it in the dashboard." >&2
  echo "Removed $name. Delete its key at the provider too." ;;
*) usage ;;
esac
