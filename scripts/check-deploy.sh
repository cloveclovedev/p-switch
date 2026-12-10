#!/bin/sh
# Check the production Compose file deploy/compose.yaml on a developer machine.
# Usage:
#   scripts/check-deploy.sh    build both images, run the stack with made-up secrets, and remove everything after
set -eu

root="$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd -P)"

if [ $# -ne 0 ]; then
  sed -n '2,4p' "$0" | sed 's/^# \{0,1\}//' >&2
  exit 2
fi

command -v docker >/dev/null || { echo "error: docker is not installed" >&2; exit 1; }

# A name of its own for each run, so that two runs stay apart.
run_id="$(od -An -N4 -tx1 /dev/urandom | tr -d ' \n')"
project="p-switch-check-$run_id"
network="$project-edge"
tmp="$(mktemp -d)"

# The variables that home-infra sets. No image knows the UID and the GID.
export P_SWITCH_IMAGE="$project-app"
export P_SWITCH_MIGRATE_IMAGE="$project-migrate"
export APP_UID=54321
export APP_GID=54321
export APP_SECRETS_DIR="$tmp/secrets"
export BACKUP_INBOX_DIR="$tmp/inbox"
export WEB_CGROUP_PARENT=

# The stack of the check has no route out of the host: the network edge of the
# check and the default network are internal. worker so sends no ping with the
# made-up key; retrieve-prices and daily-healthcheck fail, and the check
# ignores them.
cat >"$tmp/check.yaml" <<YAML
networks:
  default:
    internal: true
  edge:
    name: $network
YAML

compose() {
  docker compose --project-name "$project" --project-directory "$root/deploy" \
    --file "$root/deploy/compose.yaml" --file "$tmp/check.yaml" "$@"
}

cleanup() {
  compose --profile ops down --volumes --remove-orphans >/dev/null 2>&1 || true
  docker network rm "$network" >/dev/null 2>&1 || true
  docker image rm "$P_SWITCH_IMAGE" "$P_SWITCH_MIGRATE_IMAGE" >/dev/null 2>&1 || true
  rm -rf "$tmp"
}
trap cleanup EXIT
trap 'exit 1' HUP INT TERM

# The first five bytes of the dump in the inbox. The dump has the mode 0600
# and belongs to APP_UID, so only a container with that user reads it on Linux.
dump_magic() {
  docker run --rm --user "$APP_UID:$APP_GID" --read-only --network none \
    --volume "$BACKUP_INBOX_DIR:/backup-inbox:ro" --entrypoint head \
    "$P_SWITCH_IMAGE" -c 5 /backup-inbox/p-switch.dump 2>/dev/null || true
}

fail() {
  echo "FAIL: $1" >&2
  compose --profile ops logs --no-color >&2 || true
  exit 1
}

# Made-up secrets. The user of the containers reads the mounted files.
mkdir -p "$APP_SECRETS_DIR" "$BACKUP_INBOX_DIR"
for name in postgres_password postgres_app_password healthchecks_ping_key; do
  od -An -N16 -tx1 /dev/urandom | tr -d ' \n' >"$APP_SECRETS_DIR/$name"
  chmod 0644 "$APP_SECRETS_DIR/$name"
done
# The user of worker and export writes into the inbox.
chmod 0777 "$BACKUP_INBOX_DIR"

docker build --tag "$P_SWITCH_IMAGE" --file "$root/Dockerfile" "$root" || fail "the image of web, worker, and export did not build"
docker build --tag "$P_SWITCH_MIGRATE_IMAGE" --file "$root/Dockerfile.migrate" "$root" || fail "the image of migrate did not build"
docker network create --internal "$network" >/dev/null || fail "the network edge of the check was not created"

compose --profile ops run --rm migrate || fail "migrate did not apply the migrations"
compose up --detach --wait || fail "the stack did not start"

services="$(compose ps --all --format '{{.Service}}')"
if printf '%s\n' "$services" | grep -qx -e migrate -e export; then
  fail "up without a profile started migrate or export"
fi

# home-infra's deploy steps wait for /readyz on p-switch-web:8080 in edge.
deadline=$(($(date +%s) + 30))
until docker run --rm --network "$network" --user "$APP_UID:$APP_GID" --read-only \
  --entrypoint wget "$P_SWITCH_IMAGE" -q -O /dev/null http://p-switch-web:8080/readyz; do
  [ "$(date +%s)" -lt "$deadline" ] || fail "/readyz on p-switch-web:8080 did not succeed within 30 seconds"
  sleep 1
done
echo "ok: /readyz on p-switch-web:8080 in the network edge"

# worker runs dump-database at the start, because the job has no run yet.
deadline=$(($(date +%s) + 120))
while :; do
  result="$(compose exec -T postgres psql --username=p_switch --dbname=p_switch --tuples-only --no-align \
    --command="SELECT result FROM job_runs WHERE job_name = 'dump-database' ORDER BY started_at LIMIT 1")" \
    || fail "job_runs could not be read"
  [ -n "$result" ] && break
  [ "$(date +%s)" -lt "$deadline" ] || fail "dump-database did not run within 120 seconds"
  sleep 2
done
[ "$result" = success ] || fail "the first run of dump-database ended with $result"
# A dump in the custom format starts with PGDMP.
[ "$(dump_magic)" = PGDMP ] || fail "dump-database wrote no dump into the inbox"
echo "ok: the first run of dump-database wrote the dump"

rm -f "$BACKUP_INBOX_DIR/p-switch.dump"
compose --profile ops run --rm export || fail "export failed"
[ "$(dump_magic)" = PGDMP ] || fail "export wrote no dump into the inbox"
echo "ok: export wrote the dump"

# The user runs import once by hand, as a one-shot container of worker, with
# the dump mounted read-only. Made-up accounts and asset definitions match
# the made-up dump, so that import saves its rows.
psql() {
  compose exec -T postgres psql --username=p_switch --dbname=p_switch --tuples-only --no-align --quiet --command="$1"
}
psql "INSERT INTO accounts (name, update_method) VALUES ('Example Bank', 'manual'), ('Sample Broker', 'manual');
INSERT INTO asset_definitions (name, code, kind, price_method, price_currency, is_estimate)
  VALUES ('Example Fund', 'AAA', 'mixed', 'manual', 'JPY', false);
INSERT INTO asset_definitions (name, code, kind, price_method, is_estimate)
  VALUES ('Example Coin', 'BBB', 'crypto', 'exchange', false);" >/dev/null \
  || fail "the made-up accounts and asset definitions were not saved"
printf '[accounts]\n"Old Sample Broker" = "Sample Broker"\n' >"$tmp/accounts.toml"
chmod 0644 "$tmp/accounts.toml"
report="$(compose run --rm --no-deps \
  --volume "$root/cmd/p-switch/testdata/import.sql:/import/dump.sql:ro" \
  --volume "$tmp/accounts.toml:/import/accounts.toml:ro" \
  worker import -accounts /import/accounts.toml /import/dump.sql)" \
  || { printf '%s\n' "$report" >&2; fail "import failed"; }
holdings="$(psql "SELECT count(*) FROM holding_records WHERE record_method = 'import'")" \
  || fail "holding_records could not be read"
printf '%s\n' "$report" | grep -qx "  holding records: $holdings" \
  || { printf '%s\n' "$report" >&2; fail "the report of import does not show the $holdings saved holding records"; }
[ "$holdings" = 3 ] || fail "import saved $holdings holding records, want 3"
[ "$(psql "SELECT count(*) FROM job_runs WHERE job_name LIKE '%import%'")" = 0 ] \
  || fail "import wrote a row of job_runs"
echo "ok: import saved the made-up dump"

echo "PASS: deploy/compose.yaml"
