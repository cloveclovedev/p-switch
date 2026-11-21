# p-switch

<img src="assets/icon/icon-128.png" alt="p-switch icon" width="128" height="128">

p-switch collects the records of assets held in several accounts into one
place and shows the total value, the allocation, and the history on one
dashboard. It is a tool for one person and runs on a home server.

It replaces the stopped Python project `mkuri/finance`. There is no code yet:
the repository holds the requirement documents first.

## Documents

The documents are in Japanese. Start at [docs/ja/requirements/index.md](docs/ja/requirements/index.md).

The requirement pages are still the empty templates of `cumin-trace init`.
The Maintainer writes `docs/ja/requirements/overview.md` first. Two reference
drafts sit next to the templates and are removed once the real pages exist:

- [overview.ref.md](docs/ja/requirements/overview.ref.md)
- [technology.ref.md](docs/ja/requirements/technology.ref.md)

## Check the documents

The requirement documents follow the format of
[cumin-trace](https://github.com/cloveclovedev/cumin-trace).

```sh
cumin-trace check                 # checks the format of the requirements
scripts/render-diagrams.sh        # renders every .puml under docs/ to SVG (needs Docker)
```
