# p-switch

<img src="assets/icon/icon-128.png" alt="p-switch icon" width="128" height="128">

p-switch collects the records of assets held in several accounts into one
place and shows the total value, the allocation, and the history on one
dashboard. It is a tool for one person and runs on a home server.

It replaces the stopped Python project `mkuri/finance`. The code is at its
start: `web` shows an empty dashboard and answers its health checks, and
`worker` has no job yet.

## Run the local stack

```sh
scripts/up.sh      # needs Docker Compose, git, and curl; works from any directory
```

The command builds the image, starts `web`, `worker`, and PostgreSQL, and prints
the name of the Compose project and the address of the dashboard. It needs no
production secret: it creates a random password of PostgreSQL in
`.local/postgres-password`, which is not in git. Run it again after a change; the
data stays. The address can change each time.

The project is `p-switch-<branch>`, so each worktree has its own containers,
volume, and password. Run these commands at the top of the repository, with the
printed name:

```sh
docker compose --project-name <project> stop             # stops the stack and keeps the data
docker compose --project-name <project> down             # also removes the containers
docker compose --project-name <project> down --volumes   # resets the stack: removes the data too
```

Stop the stack before you switch the branch or remove the worktree. The volume
keeps the password of its first start, so reset the stack when
`.local/postgres-password` is lost.

## Run and test

This runs one process without the stack.

```sh
echo example-password > /tmp/postgres_password   # a dummy, enough without PostgreSQL; see below
P_SWITCH_DATABASE_PASSWORD_FILE=/tmp/postgres_password go run ./cmd/p-switch web   # serves on port 8080; Ctrl-C stops it
curl -fsS localhost:8080/livez        # in another terminal
go test -race ./...                   # needs Docker, for a throwaway PostgreSQL
```

`web` and `worker` read their settings from `config/p-switch.toml`. Run them at
the top of the repository, or name another file with `-config <path>`.

Both need the password file of PostgreSQL. `P_SWITCH_DATABASE_HOST` and
`P_SWITCH_DATABASE_PASSWORD_FILE` override the host and the path of the password
file. The password itself is never a setting. With a PostgreSQL, the file must
hold its password. `worker` needs a PostgreSQL when it
starts. `web` starts without one, and `/readyz` then answers 503.

When the tests do not find Docker, set `DOCKER_HOST` to the endpoint that
`docker context ls` shows.

## Build the image

```sh
docker build --tag p-switch .         # one image for web and worker, with the CSS
```

`go run` outside the image serves the page without CSS, because the image build
generates the CSS.

## Documents

The documents are in Japanese. Start at [docs/ja/requirements/index.md](docs/ja/requirements/index.md).

The Maintainer has written `docs/ja/requirements/overview.md` and
`docs/ja/requirements/technology.md`. The other requirement pages are filled
from them.

## Check the documents

The requirement documents follow the format of
[cumin-trace](https://github.com/cloveclovedev/cumin-trace).

```sh
cumin-trace check                 # checks the format of the requirements
scripts/render-diagrams.sh        # renders every .puml under docs/ to SVG (needs Docker)
```
