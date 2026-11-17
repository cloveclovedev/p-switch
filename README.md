# finance-v2

finance v2 collects the records of assets held in several accounts into one
place and shows the total value, the allocation, and the history on one
dashboard. It is a tool for one person and runs on a home server. The name is
provisional.

It replaces the stopped Python project `mkuri/finance`. There is no code yet:
the repository holds the requirement documents first.

## Documents

The documents are in Japanese. Start at [docs/ja/index.md](docs/ja/index.md).

- [Requirements overview](docs/ja/requirements/overview.md): problems, goal,
  scope, and phases
- [Technology](docs/ja/requirements/technology.md): the technologies and the
  reasons, and the rules of the code structure
- [Backlog](docs/ja/requirements/backlog.md): candidate features that are not
  in v0.1

## Check the documents

The requirement documents follow the format of
[cumin-trace](https://github.com/cloveclovedev/cumin-trace).

```sh
cumin-trace check                 # checks the format of the requirements
scripts/render-diagrams.sh        # renders every .puml under docs/ to SVG (needs Docker)
```
