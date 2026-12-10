# The project name and the owner check of the local stack of this worktree.
# A script sets root to the top directory of the worktree, then reads this
# file with ".". The file sets project, and defines check_owner and compose.
# It also sets worktree, ref, branch, owners, and owner.
# It needs git; check_owner and compose need docker.

: "${root:?set root to the top directory of the worktree before reading scripts/lib/stack.sh}"

# The project name is p-switch-<branch>, in the characters that Compose and
# Docker allow in every position between "p-switch-" and the "-app" of the image.
worktree="$(git -C "$root" rev-parse --show-toplevel)"
if ref="$(git -C "$root" symbolic-ref --quiet HEAD)"; then
  branch="${ref#refs/heads/}"
else
  # A detached HEAD has no branch. The path tells the worktrees apart. git gives
  # one form of the path on a file system that ignores letter case. The hash is
  # in the object format of the repository of root, whatever the current directory.
  branch="detached-$(printf '%s' "$worktree" | git -C "$root" hash-object --stdin | cut -c1-8)"
fi
project="p-switch-$(printf '%s' "$branch" | LC_ALL=C tr 'A-Z' 'a-z' | LC_ALL=C tr -c 'a-z0-9-' '-')"

# Two branches can give one project name. Never take over the containers of
# another directory. check_owner ends the calling script on an error, also
# when docker ps fails.
check_owner() {
  owners="$(docker ps --all --filter "label=com.docker.compose.project=$project" \
    --format '{{.Label "com.docker.compose.project.working_dir"}}')" || exit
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
}

compose() {
  docker compose --project-name "$project" --project-directory "$root" --file "$root/compose.yaml" "$@"
}
