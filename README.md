# p-switch

<img src="assets/icon/icon-128.png" alt="p-switch icon" width="128" height="128">

p-switch collects the records of assets held in several accounts into one
place and shows the total value, the allocation, and the history on one
dashboard. It is a tool for one person and runs on a home server.

It replaces the stopped Python project `mkuri/finance`. `web` shows the
dashboard: a warning on each account whose newest holding record is old, on
each held asset whose newest price is old, and on each held estimated asset
whose coefficient is old. The price warning also covers each asset that the
estimate of a held asset uses. Then it shows today's total, its change from
the day before and from a month before, and the trend chart of one month, one
year, or the whole period, when the period has a day. Last, it shows the
allocation and the holdings. `web` also has the pages of accounts, asset
definitions, holding records, prices, and job runs, and answers its health
checks. `worker` runs its jobs each day: it
retrieves and estimates the prices. With `backup.inbox_dir`, it also dumps the
database into that directory. With `healthchecks.ping_key_file`, it also reports the results of
the jobs to Healthchecks.io. The production stack sets both; the local stack sets
neither. The [overview of the code](docs/ja/architecture/overview.md) (in
Japanese) has the details.

## Run the local stack

```sh
scripts/up.sh      # needs Docker Compose, git, and curl; works from any directory
```

The command builds the images and starts PostgreSQL. Then the service `migrate`
applies the migrations, and `web` and `worker` start. The command prints the name
of the Compose project and the address of the dashboard. It needs no
production secret: it creates a random password of PostgreSQL in
`.local/postgres-password`, and one of the database user `p_switch_app` in
`.local/postgres-app-password`. Neither file is in git. Of the services, only `migrate` connects
as `p_switch`, the database user that owns the tables; `scripts/sample.sh` also
uses it, inside the container of `postgres`. `web` and `worker` connect
as `p_switch_app`, which reads and writes rows and cannot change the tables. Run
it again after a change; the data stays. The address can change each time.

The project is `p-switch-<branch>`, in lower case, with `-` in place of each
character other than `a-z0-9-`. A detached HEAD gives `p-switch-detached-<hash>`,
with a short hash of the path of the worktree. Each project has its own
containers, volume, and password, but some branches give one project name; the
end of this section says which. Run these commands at the top of the repository,
with the printed name:

```sh
docker compose --project-name <project> stop             # stops the stack and keeps the data
docker compose --project-name <project> down             # also removes the containers
docker compose --project-name <project> down --volumes   # resets the stack: removes the data too
docker image rm <project>-app <project>-migrate         # after down: removes the images
```

Run `stop` before you switch the branch. Run `down --volumes` before you remove
the worktree: the volume keeps the password of its first start, and the password
goes with the worktree. When `.local/postgres-password` is lost, `scripts/up.sh`
stops with an error until you reset the stack. Only the password of
`p_switch` stays in the volume: `migrate` sets the password of `p_switch_app` at
each run, so `scripts/up.sh` creates a lost `.local/postgres-app-password` again
and needs no reset for it. `web` and `worker` read that password only when they
start, so `scripts/up.sh` then starts them again. Two branches can give the same
project name, so first check that the data is not that of another worktree.
Branches whose names differ only in letter case or in characters such as `_`, `-`,
`.`, and `/` give the same project name, and so use the same volume, also in one
worktree. `down` does not remove the data: to start such a branch with empty data,
run `down --volumes` with that project name first, which deletes the data of both.

## Load the sample data

Warning: the command removes every row of the tables of p-switch in the local
stack of this worktree. The current data of the development environment is lost.

```sh
scripts/up.sh       # start the local stack first
scripts/sample.sh   # needs Docker Compose and git; works from any directory
```

The command loads the made-up data of `scripts/sample/sample.sql` into the
PostgreSQL of the local stack. It prints the project name, and the count of rows
of each table before and after the load. A second run gives the same counts; the
dates move to the day of the run. The load is one transaction as `p_switch`, so a
failed load leaves the rows as they were. When `postgres` of the project does not
run, the command says to run `scripts/up.sh`, and starts no container. The command
uses only `compose.yaml`, and no image holds the file, so the sample data never
reaches production.

## Migrations

The service `migrate` runs `p-switch migrate` from `Dockerfile.migrate`. It runs
Atlas, which applies the files of `internal/core/database/schema/migrations/` that
the volume does not hold yet. Then it sets the password of `p_switch_app` from
`.local/postgres-app-password`, and exits. It sets the password at each run, so a
new file of that password also works with a volume that exists. `web` and `worker` start only after it exits with 0.
`scripts/up.sh` runs `migrate` as its own step, before Compose replaces `web` and
`worker`. When `migrate` fails, `scripts/up.sh` ends with an error. A `web` and
`worker` that already run keep running, also after a change of the image. Read
the error with `docker compose --project-name <project> logs migrate`.

`atlas.hcl` reads the password from the Compose secret, so the password is never
an argument or an environment variable. Like `web` and `worker`, Atlas removes the
trailing newlines of the file.

To add a migration:

1. Change `internal/core/database/schema/schema.sql`.
2. Generate the migration file and `atlas.sum` with Atlas `migrate diff`, as the
   comment of `schema.sql` says. Never edit a committed migration file.
3. Run `go test ./internal/core/database/...`. The tests lint the migrations and
   check that they give the schema.
4. Run `scripts/up.sh`. `migrate` applies the new file.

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

Both connect as the database user `p_switch_app` and need its password file.
`P_SWITCH_DATABASE_HOST` and `P_SWITCH_DATABASE_PASSWORD_FILE` override the host
and the path of the password file. The password itself is never a setting. With
a PostgreSQL, the file must hold the password of `p_switch_app`. `p-switch
migrate` sets that password, so the user has a password only after `migrate`
ran. In the local stack, the file is `.local/postgres-app-password`. To connect
as another user, name another settings file with `-config <path>`. `worker`
needs a PostgreSQL when it starts. `web` starts without one, and `/readyz` then
answers 503.

When the tests do not find Docker, set `DOCKER_HOST` to the endpoint that
`docker context ls` shows.

## Build the image

```sh
docker build --tag p-switch .         # one image for web and worker, with the CSS
```

`go run` outside the image serves the page without CSS, because the image build
generates the CSS.

The chart libraries are committed files: `internal/core/page/static/d3.min.js`
(D3) and `internal/core/page/static/plot.umd.min.js` (Observable Plot). `web`
serves them from `/static/`, also outside the image. A test checks the SHA-256
of each file. The design document of the valuation names their versions.
`LICENSE-d3` and `LICENSE-plot` beside them hold their license texts.
`internal/core/page/static/trend-chart.js` draws the trend chart of the
dashboard with them, and `internal/core/page/static/allocation-chart.js` draws
one 100% stacked bar beside each table of the allocation. They are plain scripts with
no build step.

## Check the production Compose file

home-infra deploys p-switch with `deploy/compose.yaml`. Check the file on a
developer machine:

```sh
scripts/check-deploy.sh    # needs Docker Compose; removes everything that it made
```

The script builds both images and runs the file with made-up secrets, a
temporary backup inbox, and a UID and GID that no image knows. It checks
`/readyz` on `p-switch-web:8080`, the first run of `dump-database`, `export`,
and `import` of the made-up dump `cmd/p-switch/testdata/import.sql`.

## Import the past records

The subcommand `import` reads the plain SQL dump of the past product once, and
saves its holding records, prices, and rates in one transaction:

```sh
p-switch import [-config <path>] [-accounts <path>] <dump file>
```

`-accounts` names a TOML file that maps each past name of an account to the
display name of an account of p-switch:

```toml
[accounts]
"Old Sample Broker" = "Sample Broker"
```

The report goes to standard output only. A dump, a rename file, and a report
hold real figures, so keep them out of the repository. An unmatched account or
code, an invalid row, and a file that is no such dump save nothing, print the
details, and exit with 1. The log on standard error holds no account name,
code, or figure.

[docs/ja/operations/import.md](docs/ja/operations/import.md) is the procedure
of the run on the home server: where the files go, the command in the running
stack, the report, a second run, and the removal of the files.

## Restore a dump

[docs/ja/operations/restore.md](docs/ja/operations/restore.md) restores a dump
`p-switch.dump` into an empty PostgreSQL: on the home server, on a developer
machine, and for a rollback to the previous version. The test of
`internal/backup` runs the same commands.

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
