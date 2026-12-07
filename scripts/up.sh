#!/bin/sh
# Start the local stack of this worktree: web, worker, and PostgreSQL, after
# migrate applies the migrations.
# Usage:
#   scripts/up.sh    build the images, start the stack, and print the dashboard address
set -eu

root="$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd -P)"

if [ $# -ne 0 ]; then
  sed -n '2,5p' "$0" | sed 's/^# \{0,1\}//' >&2
  exit 2
fi

for tool in git docker curl; do
  command -v "$tool" >/dev/null || { echo "error: $tool is not installed" >&2; exit 1; }
done

# The project name is p-switch-<branch>, in the characters that Compose and
# Docker allow in every position between "p-switch-" and the "-app" of the image.
worktree="$(git -C "$root" rev-parse --show-toplevel)"
if ref="$(git -C "$root" symbolic-ref --quiet HEAD)"; then
  branch="${ref#refs/heads/}"
else
  # A detached HEAD has no branch. The path tells the worktrees apart. git gives
  # one form of the path on a file system that ignores letter case.
  branch="detached-$(printf '%s' "$worktree" | git hash-object --stdin | cut -c1-8)"
fi
project="p-switch-$(printf '%s' "$branch" | LC_ALL=C tr 'A-Z' 'a-z' | LC_ALL=C tr -c 'a-z0-9-' '-')"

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
# The password of p_switch_app. migrate sets it at each run, so a new file
# also works with a volume that exists.
app_password_file="$local_dir/postgres-app-password"
# web and worker read the password of p_switch_app only when they start.
app_password_created=false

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
for file in "$password_file" "$app_password_file"; do
  if [ ! -s "$file" ]; then
    # The move makes sure that an interrupted run leaves no partial password.
    od -An -N32 -tx1 /dev/urandom | tr -d ' \n' >"$file.tmp"
    mv "$file.tmp" "$file"
    [ "$file" = "$app_password_file" ] && app_password_created=true
  fi
  chmod 0644 "$file"
done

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

# migrate runs as its own step, before Compose recreates web and worker for a
# new image. A failed migration so leaves a running web and worker as they are.
compose build || fail "the images did not build"
compose up --detach --wait postgres || fail "postgres did not start"
compose up --no-deps --exit-code-from migrate migrate || fail "migrate did not apply the migrations or did not set the password of p_switch_app"
compose up --detach --wait || fail "the stack did not start"
# Compose keeps a running web and worker whose settings did not change. With a
# new password file, they would keep the old password of p_switch_app.
if [ "$app_password_created" = true ]; then
  compose up --detach --wait --no-deps --force-recreate web worker || fail "web and worker did not start again with the new password of p_switch_app"
fi

address="http://$(compose port web 8080)"
deadline=$(($(date +%s) + 30))
until curl --silent --fail --noproxy '*' --max-time 3 --output /dev/null "$address/readyz"; do
  [ "$(date +%s)" -lt "$deadline" ] || fail "$address/readyz did not succeed within 30 seconds"
  sleep 1
done

compose ps --status running --services | grep -qx worker || fail "worker does not run"

echo "project:   $project"
echo "dashboard: $address/"
