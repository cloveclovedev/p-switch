#!/bin/sh
# Load the sample data into the PostgreSQL of the local stack of this worktree.
# The load removes every row of the tables of p-switch first.
# Usage:
#   scripts/sample.sh    load scripts/sample/sample.sql, and print the counts of rows before and after
set -eu

root="$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd -P)"

if [ $# -ne 0 ]; then
  sed -n '2,5p' "$0" | sed 's/^# \{0,1\}//' >&2
  exit 2
fi

for tool in git docker; do
  command -v "$tool" >/dev/null || { echo "error: $tool is not installed" >&2; exit 1; }
done

. "$root/scripts/lib/stack.sh"
check_owner

sample_file="$root/scripts/sample/sample.sql"

# The command starts no container: only a running local stack gets the data.
if ! compose ps --status running --services | grep -qx postgres; then
  echo "error: postgres of the project $project does not run" >&2
  echo "Run scripts/up.sh first, then run scripts/sample.sh again." >&2
  exit 1
fi

# psql runs in the container of postgres and connects on its socket as
# p_switch, the user that owns the tables. The socket needs no password, so
# the command reads no password file.
psql_p_switch() {
  compose exec -T postgres psql --username=p_switch --dbname=p_switch --no-psqlrc --quiet "$@"
}

counts() {
  psql_p_switch --no-align --tuples-only --command="
    SELECT 'accounts', count(*) FROM accounts
    UNION ALL SELECT 'asset_definitions', count(*) FROM asset_definitions
    UNION ALL SELECT 'holding_records', count(*) FROM holding_records
    UNION ALL SELECT 'prices', count(*) FROM prices
    UNION ALL SELECT 'job_runs', count(*) FROM job_runs"
}

echo "project: $project"
before="$(counts)" || { echo "error: the counts of rows before the load failed" >&2; exit 1; }

# One transaction: a failed statement leaves the rows as they were.
if ! psql_p_switch --single-transaction --set=ON_ERROR_STOP=1 <"$sample_file" >/dev/null; then
  echo "error: the load of $sample_file failed; the rows are as they were" >&2
  exit 1
fi

after="$(counts)" || { echo "error: the counts of rows after the load failed" >&2; exit 1; }

# Both counts list the tables in the same order. The line "-" separates them.
printf '%s\n-\n%s\n' "$before" "$after" | awk -F'|' '
  $0 == "-" { after = 1; next }
  !after { name[++n] = $1; count[n] = $2; next }
  { count_after[++m] = $2 }
  END {
    printf "%-18s %8s %8s\n", "table", "before", "after"
    for (i = 1; i <= n; i++) printf "%-18s %8s %8s\n", name[i], count[i], count_after[i]
  }'
