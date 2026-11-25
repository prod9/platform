# The infra-lua subtree keeps its full history

- **Date:** 2026-11-25
- **PR:** manual
- **Status:** accepted
- **Supersedes:** the `--squash` in
  [2026-11-25 — Rocks are dropped; infra repos vendor `infra-lua` as a git subtree](2026-11-25-rocks-dropped-for-subtree-vendoring.md).
  Its other rulings (no rocks, plain git tags, `vendor/<lib>/src` resolution, init's one
  subtree commit, the operator's own `git subtree pull`) stand.

Current contracts: [Lua render](../spec/lua-render.md) ("Vendored libraries") and
[scaffolding](../spec/scaffolding.md) (`scaffolding/`, step 3).

## Decision

An infra repo vendors `infra-lua` with `git subtree add` and upgrades it with
`git subtree pull`, both **without `--squash`**. `platform init` runs
`git subtree add --prefix=vendor/infra-lua <url> <tag>`. The repo's history carries
infra-lua's whole history up to the vendored tag.

Ruling, chakrit, 2026-11-25: "note that when i say subtree it's to NOT use --squash and
preserve all history of infra-lua as well, amend instructions and code everywhere to fix
this fact now please"

## Why

`--squash` is a common default for vendoring, and the earlier decision took it without a
ruling. The owner's "subtree" means the unsquashed form. Its effect: the library's own
commits are part of the infra repo's history, so `git log -- vendor/infra-lua` and blame
show them instead of one squash commit per upgrade.
