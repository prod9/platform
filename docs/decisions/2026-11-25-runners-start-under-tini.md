# Runner images start under tini; deployments set `args`

- **Date:** 2026-11-25
- **PR:** manual
- **Status:** accepted
- **Supersedes:** none. Runner images previously set no ENTRYPOINT and carried the whole
  argv in CMD; a tini step was planned (`PLANS.md` item 4d, 2026-06-16) and dropped
  unimplemented on 2026-10-04.

Current contract: [frameworks](../spec/frameworks.md), "Every runner starts under tini".

## Decision

Every built-in framework's runner sets ENTRYPOINT `["tini", "--"]` and keeps the module's
command in CMD. A deployment that overrides the process sets the container's `args` (the
whole argv), never `command`, because `command` replaces the ENTRYPOINT and drops tini.

Rulings, chakrit, 2026-11-25: "do tini first fold it in now find a way to make it easy to
cross-apply to all builders" and, choosing tini as the ENTRYPOINT over a CMD prefix or an
infra-side prefix: "tini as entrypoint is fine".

## Why

- **ENTRYPOINT, not a CMD prefix.** Kubernetes `args` replaces CMD and `command` replaces
  ENTRYPOINT. With tini in CMD, any override drops it; as the ENTRYPOINT it survives every
  `args` override.
- **Not prefixed by infra-lua.** Prefixing `tini --` in the infra library would tie the
  library to what is inside platform's images and break third-party images (Postgres,
  Redis) that ship no tini.
- **Existing deployments keep running.** One that still sets `command` runs exactly as
  before, without tini, until it moves to `args`.
