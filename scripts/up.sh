#!/bin/sh
# Start the local stack of this worktree: web, worker, and PostgreSQL.
# Usage:
#   scripts/up.sh    build the image, start the stack, and print the dashboard address
set -eu

root="$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd -P)"

if [ $# -ne 0 ]; then
  sed -n '2,4p' "$0" | sed 's/^# \{0,1\}//' >&2
  exit 2
fi

for tool in git docker curl; do
  command -v "$tool" >/dev/null || { echo "error: $tool is not installed" >&2; exit 1; }
done

# The project name is p-switch-<branch>, in the characters that Compose allows.
worktree="$(git -C "$root" rev-parse --show-toplevel)"
if ref="$(git -C "$root" symbolic-ref --quiet HEAD)"; then
  branch="${ref#refs/heads/}"
else
  # A detached HEAD has no branch. The path tells the worktrees apart. git gives
  # one form of the path on a file system that ignores letter case.
  branch="detached-$(printf '%s' "$worktree" | git hash-object --stdin | cut -c1-8)"
fi
project="p-switch-$(printf '%s' "$branch" | LC_ALL=C tr 'A-Z' 'a-z' | LC_ALL=C tr -c 'a-z0-9_-' '-')"

# Docker allows "_" in fewer positions of an image name than Compose does in a
# project name.
case "$project-app" in
  *___* | *-_* | *_-*)
    echo "error: the branch $branch gives the image name $project-app, which Docker does not allow" >&2
    echo "Use a branch name that has no \"___\", no \"_\" at its start or end, and no \"_\" next to another special character." >&2
    exit 1
    ;;
esac

# Two branches can give one project name. Never take over the containers of
# another directory.
owners="$(docker ps --all --filter "label=com.docker.compose.project=$project" \
  --format '{{.Label "com.docker.compose.project.working_dir"}}')"
if [ -n "$owners" ]; then
  while IFS= read -r owner; do
    # One directory can have two paths that differ only in letter case.
    if ! [ "$owner" -ef "$root" ]; then
      echo "error: containers of the project $project belong to another directory: $owner" >&2
      echo "Use another branch, or remove those containers with: docker compose --project-name $project down" >&2
      exit 1
    fi
  done <<OWNERS
$owners
OWNERS
fi

local_dir="$root/.local"
password_file="$local_dir/postgres-password"

# A new password never matches a volume that exists.
if [ ! -s "$password_file" ] && docker volume inspect "${project}_postgres" >/dev/null 2>&1; then
  echo "error: the volume ${project}_postgres exists, but $password_file does not" >&2
  echo "The data can belong to another directory with the same project name. Restore the file, or reset the stack; README.md says how." >&2
  exit 1
fi

# The user of the container reads the mounted file, so the file is readable for
# every user. The directory keeps the other users of the host out.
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
  echo "If the logs show a wrong password, the data of ${project}_postgres can belong to another directory with the same project name." >&2
  echo "Reset the stack only if nobody needs that data; README.md says how." >&2
  exit 1
}

compose up --build --detach --wait || fail "the stack did not start"

address="http://$(compose port web 8080)"
deadline=$(($(date +%s) + 30))
until curl --silent --fail --noproxy '*' --max-time 3 --output /dev/null "$address/readyz"; do
  [ "$(date +%s)" -lt "$deadline" ] || fail "$address/readyz did not succeed within 30 seconds"
  sleep 1
done

compose ps --status running --services | grep -qx worker || fail "worker does not run"

echo "project:   $project"
echo "dashboard: $address/"
