#!/bin/sh
# Start the local stack of this worktree: web, worker, and PostgreSQL.
# Usage:
#   scripts/up.sh    build the image, start the stack, and print the dashboard address
set -eu

root="$(cd "$(dirname "$0")/.." && pwd -P)"

if [ $# -ne 0 ]; then
  sed -n '2,4p' "$0" | sed 's/^# \{0,1\}//' >&2
  exit 2
fi

for tool in git docker curl; do
  command -v "$tool" >/dev/null || { echo "error: $tool is not installed" >&2; exit 1; }
done

# The project name is p-switch-<branch>, in the characters that Compose allows.
git -C "$root" rev-parse --git-dir >/dev/null
if ref="$(git -C "$root" symbolic-ref --quiet HEAD)"; then
  branch="${ref#refs/heads/}"
else
  # A detached HEAD has no branch. The path tells the worktrees apart.
  branch="detached-$(printf '%s' "$root" | git hash-object --stdin | cut -c1-8)"
fi
project="p-switch-$(printf '%s' "$branch" | LC_ALL=C tr 'A-Z' 'a-z' | LC_ALL=C tr -c 'a-z0-9_-' '-')"

# Two branches can give one project name. Never take over the containers of
# another directory.
owners="$(docker ps --all --filter "label=com.docker.compose.project=$project" \
  --format '{{.Label "com.docker.compose.project.working_dir"}}')"
if [ -n "$owners" ]; then
  while IFS= read -r owner; do
    if [ "$owner" != "$root" ]; then
      echo "error: containers of the project $project belong to another directory: $owner" >&2
      echo "Use another branch, or remove those containers with: docker compose --project-name $project down" >&2
      exit 1
    fi
  done <<OWNERS
$owners
OWNERS
fi

# The user of the container reads the mounted file, so the file is readable for
# every user. The directory keeps the other users of the host out.
local_dir="$root/.local"
password_file="$local_dir/postgres-password"
mkdir -p "$local_dir"
chmod 0700 "$local_dir"
if [ ! -s "$password_file" ]; then
  # The move makes sure that an interrupted run leaves no partial password.
  od -An -N32 -tx1 /dev/urandom | tr -d ' \n' >"$password_file.tmp"
  mv "$password_file.tmp" "$password_file"
fi
chmod 0644 "$password_file"

compose() {
  docker compose --project-name "$project" --project-directory "$root" --file "$root/compose.yaml" "$@"
}

fail() {
  echo "error: $1" >&2
  echo "Read the logs: docker compose --project-name $project logs" >&2
  echo "The volume keeps the password of its first start. If that password is lost, reset the stack; README.md says how." >&2
  exit 1
}

compose up --build --detach --wait || fail "the stack did not start"

address="http://$(compose port web 8080)"
deadline=$(($(date +%s) + 30))
until curl --silent --fail --noproxy '*' --max-time 3 --output /dev/null "$address/readyz"; do
  [ "$(date +%s)" -lt "$deadline" ] || fail "$address/readyz did not succeed within 30 seconds"
  sleep 1
done

echo "project:   $project"
echo "dashboard: $address/"
