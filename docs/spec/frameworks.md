# Frameworks

Status: **design-of-record.** A `Framework` is the **sole owner of a project type** — it
recognizes itself (`Discover`), scaffolds itself (`Scaffold`), and knows how it is built
(`Plan` + `Execute`).
This spec owns the per-stack strategies, stack discovery, and the shared Wolfi base; it
sits at the `interpret`/`strategies` stages of the pipeline. The
[architecture spec](architecture.md) frames the pipeline and the two data models,
[engine](engine.md) owns execution, and [scaffolding](scaffolding.md) owns the scaffold
mechanism and `scaffolding/` orchestration behind `cmd/init_cmd.go` — read
[architecture.md](architecture.md) first.

## Intended catalog changes pending implementation

The intended default module timeout is **5m for pnpm frameworks**, while non-pnpm
frameworks retain **1m**. This is an explicit user-approved budget change, pending
implementation: `conf.ModuleDefaults` still applies 1m to every module today. The
default belongs to the framework, the owner of what a build of its stack costs: `conf`
leaves an unset `timeout` unset, the unit takes the module's `timeout` when it has one and
the framework's `DefaultTimeout()` otherwise, and `Scaffold` seeds the framework's default
into a fresh `platform.toml`. A module's explicit timeout remains authoritative. Module
step timeouts are separate from the smoke harness's unchanged one-minute per-test
deadline ([testing.md](testing.md)).

**`uv/basic` is intended, pending implementation**: the Python framework for projects
managed by uv, specified in the stack note "uv" below. It is discovered on `uv.lock`,
checked after `pnpm/basic` and before `Dockerfile`, with layout `basic` and family
`interpreted`.

**`cargo/basic` is intended, pending implementation**: the Rust framework for a single
Cargo package, specified in the stack note "Cargo" below. It is discovered on
`Cargo.toml`, checked after `go/basic` and before `pnpm/static`, with layout `basic` and
family `native`. With both added, the discovery table below reads `Infra`, `GoWorkspace`,
`GoBasic`, `CargoBasic`, `PNPMStatic`, `PNPMBasic`, `UVBasic`, `Dockerfile`.

**The pnpm frameworks' provisioning and test step are intended, pending
implementation**: Node from node-build at the version the repo's `.node-version` names,
and a `test` step running `pnpm run --if-present test` (stack note "pnpm" below). Today
Node comes from `tj/n` (`n install lts`) and the pnpm frameworks run no tests.

## The `Framework` contract

A framework is a stateless value (an empty struct) implementing `framework.Framework`. It
carries per-stack knowledge and nothing else — no config, no engine handle, no build
state. Nine methods:

| Method                                                    | Returns   | Role                                                                 |
| --------------------------------------------------------- | --------- | -------------------------------------------------------------------- |
| `Name() string`                                           | id        | Stable id (`go/basic`, `pnpm/static`, …); module's `framework` value |
| `Layout() Layout`                                         | shape     | `basic` \| `workspace` — module topology                             |
| `Discover(wd string) bool`                                | detect    | True if this stack owns `wd` (scaffold-time only)                    |
| `Vendors() []scaffold.Vendor`                             | libraries | Git-subtree libraries init vendors before planning (usually nil)     |
| `ScaffoldVars(wd) []string`                               | inputs    | Operator inputs to prompt at init, by name (usually nil)             |
| `Scaffold(ctx, wd, env, inputs) Spec`                     | seed      | The framework's full, **resolved** contribution (below)              |
| `DefaultTimeout() time.Duration`                          | budget    | Per-step timeout of a module that sets no `timeout`                  |
| `Plan(*BuildUnit) []Step`                                 | steps     | The ordered steps this unit's build is made of                       |
| `Execute(ctx, client, *BuildUnit, Step, in) (out, error)` | container | Run **one** step: container in → container out                       |

`Discover`, `Vendors` and `Scaffold` are scaffold-time: the build path reads `[modules]` (which pins
`Name`), it never re-discovers.

`Plan` and `Execute` are handed the raw `*dagger.Client` (on `Execute`) and a
fully-resolved `BuildUnit` (workdir, arch, env, command, asset dirs, image name, vars) —
never the engine. Per architecture's consumer-defined-interface rule the strategy needs
only a client, which is what keeps `framework` from importing `engine`.

## Steps — the framework is dumb, one step at a time

A framework does **not** own the build loop. It answers two questions: *what steps does
this unit take* and *how do I run one of them*. The engine drives.

```go
type Step string   // opaque label; Stringer
```

`Step` is an opaque label, nothing more — no payload, no closure, no `map[Step]opFn`. A
framework's `Plan` returns its ordered steps; `Execute` switches on the `Step` it is
given, does that stage's work, and returns the container the next step should receive. The
first step receives a nil container (it establishes the base); each subsequent step
receives its predecessor's output.

**The container is the chaining medium, not the contract.** A step is not obliged to
transform what it is handed: a step that does its work on the *host* and passes its input
straight through is a legitimate step, not a degenerate one.
What every step owes is a container for its successor — nothing about where its work
happens. Nothing is stored between calls — the framework holds
no build state, so a plan can be recomputed at any time and the engine always drives the
latest one.

🚨 **Step granularity IS log granularity.** The engine times every step and flushes that
step's captured output at its boundary, so a long step is a long silence with no remedy
short of cutting it into smaller steps. "Every time-taking step is visible and timed" is
therefore a **constraint on how `Plan` is authored**, not a UX preference: exec-heavy work
(dependency fetch, test, compile, image assembly) each earns its own `Step`. Steps with no
exec at all — the `Infra` framework's pure `WithDirectory` tree write — are still timed,
they are simply silent.

`Scaffold` is **rich, per-framework** — not an empty seam. It returns the framework's full
contribution to a fresh repo (`scaffold.Spec`): its `platform.toml` module, the default
`[vars]` it seeds, the files it ships, and the default `strategy` value it seeds. The
framework owns resolution — which operator input fills which template hole — so the files
come back **resolved** and `scaffolding.Target` carries the framework resolved by
`Discover`; `cmd/init_cmd.go` prompts for the `ScaffoldVars` it exposes, then asks the
target to plan `platform.toml` and the finished bytes.
There is **no `IsInfra` / app-vs-infra predicate**: `Infra.Scaffold` simply *does more*
(its `Vendors` names `infra-lua`, and its `Scaffold` contributes the cluster baseline from
the vendored templates and a `strategy="rolling"` seed), so the
app/infra distinction is pure `Scaffold` polymorphism. The `scaffold.Spec`/`scaffold.File`
shapes and the resolve mechanism live in [scaffolding](scaffolding.md).

## Layouts

The module's topology on disk. Selects how build steps root the Dagger host directory.

| Layout      | Meaning                                             | Marker                           |
|-------------|-----------------------------------------------------|----------------------------------|
| `basic`     | Single self-contained module; `WorkDir` is the root | `go.mod`, `pnpm-lock.yaml`, …    |
| `workspace` | Module is one member of a multi-module workspace    | `go.work`, `pnpm-workspace.yaml` |

Workspace frameworks root the host directory one level **up** from the module
(`filepath.Join(unit.WorkDir, "..")`) so the workspace file and sibling modules come into
the build, then select the target module by name.

## Runtime shape families

A **descriptive taxonomy, not a contract method** — the family names what has to be present
in the runtime container to run the artifact. Orthogonal to the build language; it
describes what a framework's runner stage lays down.

| Family        | Produces                                     | Runtime needs                | Examples             |
|---------------|----------------------------------------------|------------------------------|----------------------|
| `native`      | Machine-native binary                        | Nothing but the binary       | Go, Rust             |
| `bytecode`    | Non-native binary                            | A VM/runtime                 | Java, Erlang, Elixir |
| `interpreted` | Bundled/packaged sources (no build artifact) | Same toolchain as buildtime  | Node, Rails          |
| `static`      | Static asset bundle                          | A webserver only, no runtime | Astro, Hugo, HTML    |
| `custom`      | Anything; escapes the taxonomy               | Whatever the build defines   | Dockerfile, Infra    |

`native` copies just the compiled binary into a lean runner. `interpreted` carries build
output plus `node_modules`. `static` drops in Caddy and the built bundle with no language
runtime. `custom` owns its own base and runtime entirely (Dockerfile uses
the user's `FROM`; `Infra` packs a `FROM scratch` manifest image).

## Discovery — first match wins

The package-level `framework.Discover(wd)` resolver walks the known frameworks in order and
returns the **first** whose `Discover` is true. `FindFramework(name)` resolves a framework
by `Name` for the build path (reads the `[modules]` `framework` key; the legacy `builder`
key is a deprecated read-alias — scaffolding writes only `framework`). The list is
**order-sensitive** — several stacks' markers coexist in one tree, so the broader/more-specific
match must be checked before the one it would also satisfy.

Implemented order and detection rules:

| # | Framework     | Name             | Layout      | Family        | Detects on                                   |
|---|---------------|------------------|-------------|---------------|----------------------------------------------|
| 1 | `Infra`       | `platform/infra` | `basic`     | `custom`      | Dir name contains `infra` (glob, not a file) |
| 2 | `GoWorkspace` | `go/workspace`   | `workspace` | `native`      | `go.work`                                    |
| 3 | `GoBasic`     | `go/basic`       | `basic`     | `native`      | `go.mod`                                     |
| 4 | `PNPMStatic`  | `pnpm/static`    | `basic`     | `static`      | `astro.config.mjs`                           |
| 5 | `PNPMBasic`   | `pnpm/basic`     | `basic`     | `interpreted` | `pnpm-lock.yaml`                             |
| 6 | `Dockerfile`  | `dockerfile`     | `basic`     | `custom`      | `Dockerfile`                                 |

**There is no Node workspace framework.** `pnpm/workspace` was removed: the Node ecosystem
has no shared way to declare a workspace or to ship one member of it, and pnpm reads its
own file rather than the `workspaces` field npm, Yarn and Bun share. A pnpm workspace root
now matches `pnpm/basic` on its lockfile and is not built as a workspace; a
`platform.toml` naming `pnpm/workspace` fails as an unknown framework. Why, and what a
replacement would have to settle:
[no-node-workspace-framework](../decisions/2026-11-10-no-node-workspace-framework.md).

Why the order holds:

- **Infra first** — the `Infra` framework's `Discover` heuristic is a directory *name*
  glob, not a file marker; `apps/` is a poor marker (an ordinary app may also carry
  `apps/`). Checked ahead of file markers so an infra repo never mis-detects on a stray
  lockfile.
- **Workspace before basic** (2 before 3) — a Go workspace repo also holds `go.mod`
  files. The workspace marker is the broader truth, so it must win before the basic marker
  it would also trip.
- **`pnpm-workspace.yaml` is not a workspace marker.** From pnpm v10 every repo carries
  it — it is where all non-auth settings live, including the `allowBuilds` approvals a
  single-package repo must commit — so no framework discovers on it.
- **Static before basic** (4 before 5) — an Astro project carries `pnpm-lock.yaml` too;
  the `astro.config.mjs` signal is the more specific one and must be checked first, else
  every Astro repo detects as `pnpm/basic`.
- **Dockerfile last** — the escape hatch. It bypasses the Wolfi base and package
  conventions and emits a runtime warning; every language-specific framework is preferred,
  so it only wins when nothing else matched.

## The shared base

Every framework except `Dockerfile` (own `FROM`) and `Infra` (`FROM scratch`)
starts from
`BaseImageForUnit` — Chainguard's Wolfi base (`cgr.dev/chainguard/wolfi-base`), small,
regularly patched, shared across all language stacks.

**Wolfi is glibc-based** (`glibc` is installed in the bare base; there is no musl). That is
the answer to every "will this prebuilt binary run?" question here — stock Linux binaries
and CGO builds work unmodified, and nothing needs a musl variant. Do not describe this base
as musl or "glibc-free"; it is neither.

- **Never pinned.** `BaseImageName` is `cgr.dev/chainguard/wolfi-base:latest` — a floating
  tag, resolved at build time, never a digest. Wolfi is rolling and the repository carries
  exactly one real tag (`latest`), so there is no version to track even if we wanted one.
  Userland is refreshed every build via `apk update && apk upgrade`.
- **apk cache mount.** `/var/cache/apk` mounts the persistent `platform-apk-cache` volume
  so package pulls survive across builds.
- **`CacheBuster`.** A const written into the image (`/<CacheBuster>`) to force Dagger and
  Docker to invalidate cached base layers across all environments. Bump it to shed a stale
  base layer.

The base lays down a fixed FHS-style tree so an operator shelling in always finds things
in the same place: `SrcDir` (`/platform/src`, build workspace), `BinDir` (`/platform/bin`,
on `PATH`), `RunDir` (`/platform/run`, runtime workdir). Package sets are applied via
`withBuildPkgs` (`build-base git curl bash` + extras) for the build stage and
`withRunnerPkgs` (`ca-certificates curl mailcap netcat-openbsd tzdata` + extras) for the
runner; `withCaddyServer` adds Caddy for the static family. The `go/basic` runner adds
no extra packages: `git` was carried only for platform's own server image, whose worker
shelled out to `git` at runtime, and platform has no server and publishes no image of
itself
([go-import page served by Cloudflare](../decisions/2026-11-25-go-import-page-served-by-cloudflare.md)).
`mailcap` is carried only to
lay down `/etc/mime.types` — the Wolfi base ships neither that file nor `/etc/mailcap`, and
a server without the table falls back to a built-in list that misses modern types (`.woff2`
among them), so assets go out with the wrong `Content-Type`. It belongs to every runner,
not just the static family.

🚨 **The base is Wolfi, not Alpine — never resolve a package against Alpine's index.** Both
use `apk` and the names often coincide, which is exactly what makes the wrong lookup pass
review. How to resolve one properly: [`../vendor/wolfi.md`](../vendor/wolfi.md).

## Toolchains install at their own default paths

A toolchain platform provisions goes where its own installer puts it when given no
options. Platform sets no install-directory variable and invents no path of its own, so a
toolchain inside a platform image sits where its documentation, and anyone who has
installed it by hand, expects to find it. A cache volume mounts at the directory the tool
already uses for its cache.

Where an installer has no default location, platform uses the FHS place for locally
installed software, `/usr/local`, which is already on `PATH`. node-build is the one such
case: its command takes the destination as a required argument.

| Toolchain | Installed by                  | Location                                                         |
| --------- | ----------------------------- | ---------------------------------------------------------------- |
| Go        | `GOTOOLCHAIN`                 | Go's module cache                                                |
| Node      | node-build                    | `/usr/local` (no default exists)                                 |
| Rust      | rustup                        | rustup's and Cargo's homes; binaries in `$HOME/.cargo/bin`       |
| uv        | Astral's standalone installer | `~/.local/bin`; managed Pythons open (stack note "uv")           |

## Every runner starts under tini

Every runner image a built-in framework produces runs its process under
[tini](https://github.com/krallin/tini), Wolfi's `tini` package (`/usr/bin/tini`):

- **ENTRYPOINT** is `["tini", "--"]`, the same in every runner.
- **CMD** is the module's command: its `cmd` or the framework's default, then its `args`
  or the framework's default args (`go/basic`'s binary named for the module, `pnpm/basic`'s
  `node .`, `pnpm/static`'s Caddy invocation).

tini is PID 1, so the app is not: tini forwards `SIGTERM` and `SIGINT` to the app and
reaps orphaned children. The kernel gives PID 1 no default signal actions, so an app
running as PID 1 that installs no handler of its own (Node does not, for `SIGTERM`)
ignores `SIGTERM` until Kubernetes kills it after the grace period, and ignores `Ctrl-C`
under `preview`.

One unit owns the start command: `withStart` in `framework/base.go` sets both ENTRYPOINT
and CMD; every runner's last step calls it, and no framework sets an entrypoint or default
args any other way. `tini` itself is in `withRunnerPkgs`' fixed set,
which every runner already applies. A new framework's runner therefore gets tini by
calling the two helpers it already needs. `Dockerfile` (the user's image) and `Infra`
(a scratch manifest image that never runs) are outside this.

**The deploy side sets `args`, never `command`.** A Kubernetes container's `command`
replaces the image's ENTRYPOINT and `args` replaces its CMD, so a deployment that sets
`command` runs the app without tini. A deployment that runs a platform image with another
process puts the whole argv in `args`: `args = {"api", "--serve"}`, `args = {"worker"}`.

## The static family's HTTP surface

`static` runners serve `RunDir` with Caddy from a platform-authored config at
`/etc/caddy/Caddyfile` — `caddy run --config`, never the `caddy file-server` subcommand. The
subcommand serves files correctly, and its flags reach the listener, compression and the
access log, but response headers, cache policy, error pages, trusted proxies and the admin
endpoint have no flags at all. Those are reachable only through a Caddyfile, so the file is
the contract and the subcommand is not an alternative.

The config lives at Caddy's own packaged path, outside `RunDir` — a config file under the
served root is a config file the world can download.

**The Caddyfile is a constant.** Nothing in it is derived from the project being built — the
served root, the listen address and every header are the same bytes in every static image,
because the framework's only input contract is the one output directory it copies to
`RunDir`. Exactly one Caddy invocation exists anywhere in platform: the runner's default
args.

**The listen port is `{$PORT:3000}` — an env reference, not a value platform holds.** Caddy
is the application in a static image, and an application reads its own port from the
environment; the Caddyfile spells that read out and the deployment supplies the answer, or
does not and gets 3000. The bytes are identical in every static image, so this is a constant
in the sense above: platform writes the same reference every time and never resolves it,
never reads the module's `port` into the image, and never sets `PORT` on the container.
Caddy substitutes it before parsing, at container start —
[`../vendor/caddy.md`](../vendor/caddy.md).

**The served root is written from `RunDir`, never spelled out.** `RunDir` is platform's
own constant and the directory the framework has just copied the bundle into; a second
literal of the same path in the config is a copy that goes stale silently the day the FHS
tree moves. Deriving the root from the constant is not deriving it from the project, so
the Caddyfile stays a constant in the sense the ruling means.

| Concern        | Rule                                                                    |
|----------------|-------------------------------------------------------------------------|
| Listen         | `:{$PORT:3000}` — the environment's, defaulted, never platform's        |
| Served root    | `RunDir`                                                                |
| `Content-Type` | Go's `mime.TypeByExtension` over `/etc/mime.types`, plus `nosniff`      |
| Compression    | `encode zstd gzip` — responses ≥512 bytes of a compressible type        |
| Caching        | `public, max-age=0, must-revalidate` on every response                  |
| Errors         | `handle_errors` serves `/{err.status_code}.html` at the error's status  |
| Access log     | JSON on stdout; `trusted_proxies private_ranges` for the real client IP |

Caddy's own behavior behind these rules — where `Content-Type` comes from, what `encode`
defaults to, what `handle_errors` does to the status — is
[`../vendor/caddy.md`](../vendor/caddy.md). What we choose given that behavior:

- **The MIME table is the whole Content-Type story**, so `mailcap` supplying
  `/etc/mime.types` (above) is what makes types correct for free, and a type missing from
  it can only be forced per-path with a `header` rule.
  `X-Content-Type-Options: nosniff` follows from it: having got the type right, forbid the
  browser from guessing otherwise.
- **One cache tier, because platform cannot know which files are content-addressed.** An
  immutable, year-long tier is only safe over filenames that change with their contents, and
  the framework is handed a directory, not a bundler's manifest — a wrong guess serves a
  stale asset for a year. So everything revalidates, and `ETag`/`Last-Modified` make the
  common case a 304.
- **Error pages keep their status.** The rewrite to the status-named page does not reset
  the code, so a missing page is a real 404 with a real body. A project that ships no
  `404.html` gets a bodiless 404.

The container's own port is the container's business. Platform writes the `PORT` reference
and stops there: it does not read the module's `port` into the image, set `PORT` on the
container, declare an exposed port, or otherwise reach inside. `port` is `preview`'s
forwarding input and nothing else — a static site previewed on a port other than 3000 needs
`PORT` in the module's `[env]` to match, and platform will not infer it.

Deliberately absent, by convention rather than config: CSP, HSTS, and `X-Frame-Options`
(per-app policy the origin cannot know, and the gateway's ground), precompressed sidecars
(nothing in the build emits them, and searching for them costs three stats per request),
SPA fallback (`static` is multi-page), and h2c and directory browsing (nothing has asked for
either).

## Test-in-build is a hard gate

A framework runs the module's tests **inside the image build**, as their own `Step` ahead
of the compile step, wherever its ecosystem has one test command its community agrees
on. Because Dagger fails the build on a non-zero exec, that step fails the run — **green
tests are a baked-in, non-configurable precondition of the image** — a red suite is a
failed build, and there is no skip-tests opt-out. Full rationale:
[test-in-build-is-a-hard-gate](../decisions/2026-07-05-test-in-build-is-a-hard-gate.md).

**Platform runs only the ecosystem's own test command, never one it invents.** Where no
single command is the community's, the framework has no test step rather than a
platform-chosen runner:

| Framework      | Test step                                                      |
| -------------- | -------------------------------------------------------------- |
| `go/basic`     | `go test -v ./...`                                             |
| `go/workspace` | `go test -v` across every workspace module                     |
| `cargo/basic`  | `cargo test --locked`                                          |
| `pnpm/basic`   | `pnpm run --if-present test`                                   |
| `pnpm/static`  | `pnpm run --if-present test`                                   |
| `uv/basic`     | none: pytest and Django's `manage.py test` are both in use     |

`--if-present` is pnpm's own flag: a package with no `test` script has no tests to run,
and the step passes, as `go test` does over a package with no test files.

## The build step sees the repository

Every build step separated from its runner — `StepBuild` in `go/basic`, `go/workspace`,
`pnpm/basic` and `pnpm/static` — mounts the repository's `.git` directory, the one at the
git root. It is **mounted, never copied**, so it never enters an image layer, and the runner
never receives it. The default `.git` entry in `excludes` keeps it out of the host
directory every step copies from; the build step mounts it regardless.

The mount exists so that git works unmodified inside the build: VCS stamping, `git
describe`, history-dependent tools and a project's own scripts all see a real repository.
When `.git` is a file (a git worktree), the build step follows
its `gitdir:` pointer and that directory's `commondir`, and mounts each target at the same
absolute path it has on the host, so the pointers resolve inside the container unchanged.

The same step, and no other — not `deps`, not `test`, not the runner — carries four
environment variables. Platform sets them on the host; none is read from the mount:

| Variable           | Value                                                                            |
|--------------------|----------------------------------------------------------------------------------|
| `BUILD_MODULE`     | The module's `[modules]` name in `platform.toml`                                 |
| `BUILD_REPOSITORY` | The `repository` value in `platform.toml`, as written                            |
| `BUILD_REVISION`   | `git rev-parse HEAD` of the checkout being built, on every build                 |
| `BUILD_VERSION`    | The release tag: the newest release name `publish` resolves and pushes under     |

A module outside any git repository gets no mount. `BUILD_REVISION` is **unset** when the
repository has no commit yet, such as right after `git init`.

`BUILD_VERSION` is **unset** when the build has no release tag — a `build` or
`preview`, and a `rolling` publish, which cuts no git tag
([releases](releases.md)). Platform adds no image labels for any of these values.

## Stack notes

- **Go** — pins the exact toolchain from `go.mod`/`go.work` via native `GOTOOLCHAIN`
  (`withGoVersion`); mounts per-version module and build caches (`withGoCaches`). go.mod/
  go.sum (and every member's in workspace) are copied and `go mod download`-ed before the
  full source, so the dependency layer keys on manifests alone. Runner carries only the
  compiled binary.
- **Cargo** (`cargo/basic`, pending implementation) — a single Cargo package, named by its
  `Cargo.toml`.

  **rustup and Rust come from upstream, never the distro.** `StepBase` installs rustup
  with its own installer (`sh.rustup.rs`, `-y --no-modify-path --profile minimal
  --default-toolchain stable`) at its default homes. The `deps` step then runs
  `rustup toolchain install` with no toolchain named, which installs or updates the active
  one: the package's `rust-toolchain.toml` (or legacy `rust-toolchain`) when it has one,
  else `stable`. Platform names no Rust version. The registry cache under Cargo's home
  mounts a persistent volume, `platform-cargo-cache`; `target/` stays in the build's own
  layers, so the compiled binary is a file the runner can copy.

  The dependency step copies the whole package, not the two manifests Go's copies: Cargo
  refuses a manifest with no target (`src/main.rs`, `src/lib.rs`, `[lib]` or `[[bin]]`), so
  `cargo fetch` cannot run on `Cargo.toml` and `Cargo.lock` alone. The registry cache
  volume is what keeps a source edit from downloading the crates again.

  | Step           | Does                                                                                    |
  | -------------- | --------------------------------------------------------------------------------------- |
  | `base`         | Wolfi base, build packages, rustup with `stable`, the unit's env                        |
  | `deps`         | the package's sources; `rustup toolchain install`; `cargo fetch --locked`               |
  | `test`         | `cargo test --locked`                                                                   |
  | `build`        | `cargo build --release --locked --bin <bin>`                                            |
  | `build-runner` | bare base, runner packages, unit env, `target/release/<bin>` in `BinDir`, assets, start |

  **The binary is the module's name unless `cmd` names another**, as in `go/basic`:
  `<bin>` is `cmd`, else the module's `[modules]` name, and CMD is that binary then `args`,
  under tini. A crate whose binary target is named differently sets `cmd`; a name that
  matches no target fails the build at `cargo build`, in cargo's own words.

  Out by convention: Cargo workspaces (a workspace root's `Cargo.toml` also matches, and
  builds as one package), system packages, and cross-compilation (the unit's arch is the
  container's).
- **pnpm** — Node comes from nodejs.org via node-build, installed to `/usr/local` at the
  exact version the repo's `.node-version` names; corepack from the npm registry
  (`npm install -g corepack`), and pnpm via corepack. node-build is cloned from its default
  branch, because node-build itself carries the definitions of the Node versions it can
  install, and an older node-build does not know a newer Node. node-build does not
  read `.node-version` itself (only nodenv does): the framework reads the file, trimmed of
  whitespace, and passes the version to `node-build <version> /usr/local`. `pnpm/basic`
  serves via bare `node`; `pnpm/static` serves the built bundle with Caddy under the HTTP
  surface above.

  **The `pnpm/basic` runner is the dependency stage plus the built bundle.** It repeats
  `StepBase` and `StepDeps` call for call, so Dagger reuses those layers and the runner's
  `node_modules` is the one installed in `SrcDir` in that same lineage — no second
  install, and nothing copied from another image. Runner packages come after that prefix.
  The install is the full one, `devDependencies` included: JavaScript packages often list
  runtime imports under the wrong key, and a production-only install would break those
  apps at start.

  The bundle is copied into `RunDir` and `RunDir/node_modules` is a symlink to
  `SrcDir/node_modules`. Node resolves a bare import only by walking up from the importing
  file, and `NODE_PATH` does not apply to ESM; SvelteKit's `adapter-node` leaves the app's
  `dependencies` as bare imports, so without the link every server-side runtime import
  fails with `ERR_MODULE_NOT_FOUND`. `node_modules` itself never crosses images: native
  addons link against the image that ran the install.

  **Bare `node` is the interpreted runners' default command on purpose.** The runner's
  default args are a runtime entrypoint over an already-built bundle, and pnpm is a
  build-time tool, not a runtime supervisor — routing the entrypoint through `pnpm start`
  would add a process layer and require every application to carry a `start` script that
  itself invokes the runtime. A module names its own entrypoint with `cmd`/`args` in
  `platform.toml`; unset, the interpreted families fall back to `node .`.

  **The default build directory follows the family's own bundler, not one house value.**
  A module's `build_dir` overrides it; unset, each pnpm framework falls back to what the
  toolchain it discovers actually emits:

  | Framework     | Default | Because                                                                                |
  |---------------|---------|----------------------------------------------------------------------------------------|
  | `pnpm/basic`  | `build` | SvelteKit `adapter-node` defaults its `out` to `build`                                 |
  | `pnpm/static` | `dist`  | `pnpm/static` discovers on `astro.config.mjs`, and Astro defaults `outDir` to `./dist` |

  One shared default across the two would be wrong for at least one of them, and wrong
  in the way that costs the most: the runner copies a directory that was never emitted, so
  the failure lands at the copy rather than at the misconfiguration. A testbed that sets
  the bundler's output to match platform's default hides exactly this — each testbed
  therefore leaves its bundler at *its* default, and platform is what meets it.

  **Which base a runner descends from follows the family, and is where image size is won or
  lost.** The interpreted runners descend from the pnpm base because `node_modules` and Node
  itself must be in the running image. The `static` runner must not: it descends from the
  bare base like the Go runners do, so Node, corepack, the build packages and `node_modules`
  stay in the build. Getting this wrong is invisible in every test — the site serves
  identically either way — and cost a 1.13GB image where 96MB serves the same bytes.

  🚨 **Platform declares no Node or pnpm toolchain version — never pin them here.**
  Node is the exact version in the repo's `.node-version`; pnpm is whatever the repo's
  `package.json` `packageManager` field says, which corepack resolves per-project. Platform
  declares no Node or pnpm version of its own, and a repo without `.node-version` or
  `packageManager` is simply not built — platform is opinionated about how each stack
  builds, and the way is to always declare it. `engines.node` is not read: it is a range,
  and resolving a range would be platform's own reading of npm's semver grammar. This is
  the same rule as the Wolfi base above: platform supplies no pin for this base or these
  two toolchains. Go toolchains and baseline component versions retain their separately
  specified pins.

  **Corepack is installed on its own, never assumed to ride with Node.** Node 25 and later
  no longer bundle corepack; its upstream, the Node.js project's `corepack` package, ships
  on npm instead. A Node 25 or later install carries no `corepack`, so provisioning
  installs it from npm with the npm that Node does carry, unpinned. Relying on the bundled copy fails every pnpm build with
  `exec: "corepack": executable file not found in $PATH`.

  🚨 **This provisioning is deliberate — never "simplify" it to distro packages.** Never
  `apk add nodejs`/`corepack`. Node, corepack, pnpm, and the distro are four uncoordinated
  maintainer groups; sourcing Node from the distro adds a party whose repackaging borks
  the seams downstream (linux-wifi-driver style). Stay closest to the least-magic,
  most-reliable upstream. pnpm over npm because npm is slow; corepack because it is
  Node-sanctioned and narrow-jobbed, not a version-juggler like nvm. Installing corepack
  with npm still takes it from its own upstream, not the distro. A cache or build
  failure in this step is **never** a reason to switch to apk — shed the cache with
  `platform clean` (first-line diagnostics for any "worked on a fresh checkout but not
  here" failure) and fix the real cause.

  🚨 **The dependency layer carries `pnpm-workspace.yaml`, not just the two manifests.**
  From pnpm v10 that file is the *only* place non-auth settings live — `.npmrc` keeps auth
  and registry alone — and it is where `pnpm approve-builds` records which dependencies may
  run install scripts (`allowBuilds`; `onlyBuiltDependencies` pre-v11). A dep layer copying
  only `package.json` + `pnpm-lock.yaml` therefore drops approvals the repo has already
  committed, and every dependency needing a build script silently goes unbuilt. Build
  approval is **repo state**: the repo runs `pnpm approve-builds` and commits the result,
  and platform's job is only to stop hiding the file — no platform config key, no
  `--dangerously-allow-all-builds`, which would diverge from what the developer gets
  locally. The basic and static frameworks select the manifests by include-filtering the
  host directory, so an absent `pnpm-workspace.yaml` is simply not copied.
- **uv** (`uv/basic`, pending implementation) — a Python project managed by uv, named by
  its `uv.lock`.

  **uv and Python come from Astral, never the distro.** `StepBase` installs uv with
  Astral's standalone installer at its default location; uv then downloads the Python the
  project declares (`.python-version`, else `requires-python`). Platform names no Python
  version. **Open:** where that Python lives. uv's default is under the build user's home
  (`~/.local/share/uv/python`), the venv keeps pointing at it, and a pod running as
  non-root may not be able to read it; the uv slice settles this before code. Fixed
  environment:
  `UV_PYTHON_PREFERENCE=only-managed` (never a distro Python), `UV_COMPILE_BYTECODE=1`,
  `UV_LINK_MODE=copy` (the uv cache is a mounted volume, `platform-uv-cache`, so packages
  are copied out of it, never hard-linked into it).

  **The project lives in `RunDir`.** Python has no build artifact: the sources are what
  runs, and a project's own paths (Django's `manage.py`, relative config files) resolve
  from its root. Every step works in `RunDir`, the venv is `RunDir/.venv` on `PATH`, and a
  host `.venv` is never copied in.

  | Step           | Does                                                                                                    |
  | -------------- | ------------------------------------------------------------------------------------------------------- |
  | `base`         | Wolfi base, build packages, uv, the env above, the unit's env                                           |
  | `deps`         | copies `pyproject.toml`, `uv.lock`, `.python-version`; `uv sync --frozen --no-dev --no-install-project` |
  | `build-runner` | `deps` plus the sources, `uv sync --frozen --no-dev`, runner packages, the start command                |

  The dependency layer keys on the three manifests alone, as Go's does on `go.mod`. There
  is no test step: Python has no test command its community agrees on ("Test-in-build is a
  hard gate" above). The runner keeps the build packages: it descends from `deps`, the
  interpreted family's rule, and a dependency built from source at runtime needs them.

  **A module sets `cmd`; there is no default command.** Python has no convention platform
  can read for "the app's process": `[project.scripts]` is installed only for a packaged
  project, and Django runs through `manage.py`. Platform does not check for it
  ([architecture.md](architecture.md), "`platform.toml` is not validated beyond
  decoding"): a module without `cmd` builds an image with nothing to start. CMD is `cmd`
  then `args`, under tini: a Django module sets `cmd = "python"`,
  `args = ["manage.py", "runserver", "0.0.0.0:8000"]`.

  Out by convention: system packages and post-sync steps (a module needing them stays on
  `Dockerfile`), an image user (the pod's `securityContext` sets it), uv workspaces.
- **Dockerfile** — `host.DockerBuild` on the user's `Dockerfile`; env becomes build args.
  Discouraged: bypasses Wolfi, the apk cache, and package conventions; warns at build
  time.
- **Infra** — one step, `build`, in-process and exec-free. It calls `gitops.Render` (each
  `apps/*.lua` run on the sandboxed Lua 5.1 VM against the libraries vendored under
  `vendor/` → manifest tree), then
  writes the whole tree into a `client.Container()` with no `From` (scratch) in **one**
  `WithDirectory` — a per-file `WithNewFile` walk yields a multi-layer image and Flux's
  source-controller extracts only one layer, so `prune` then wipes the cluster. A render
  error fails the step before any tree is written. The published layer is
  a tar+gzip of exactly those files, which Flux's `OCIRepository` `layerSelector`
  extracts; kustomize-controller applies the YAML. Render has one route, Lua: there is no
  CUE evaluation and no `.platform` directive route. Render internals — the sandbox,
  `require` over `vendor/`, `platform.vars`, templates — are
  [lua-render.md](lua-render.md); the rulings are
  [cue-dropped-for-lua-render](../decisions/2026-11-25-cue-dropped-for-lua-render.md),
  [dsl-removed-for-lua-templates](../decisions/2026-11-25-dsl-removed-for-lua-templates.md),
  [validation-left-to-flux](../decisions/2026-11-25-validation-left-to-flux.md) and
  [rocks-dropped-for-subtree-vendoring](../decisions/2026-11-25-rocks-dropped-for-subtree-vendoring.md).
  Infra delivery is the ordinary `publish` verb — see
  [infra-publishes-as-plain-image-retire-oras](../decisions/2026-07-05-infra-publishes-as-plain-image-retire-oras.md).

## Frameworks and the build model

**The way to get a build running is an `engine` entrypoint — source input + module names in,
results out.** Reaching into `framework` to assemble units by hand is not the normal path:
it means naming an arch the engine is there to decide, and holding a unit before a build
that would hand it back on `BuildResult.Unit` anyway. Do it only when a caller genuinely
needs something no entrypoint exposes, and treat that need as a missing engine verb
([engine.md](engine.md) §No dagger verbs outside `engine/`).

`framework.Units(cfg, modnames, arch)` turns config into `[]*BuildUnit` — one unit per
selected module, all built for the given arch. The arch arrives already resolved by the
engine entrypoint that is about to build ([engine.md](engine.md) §Arch targets); this
layer writes it into each unit and never asks what it is for. It returns the slice
directly: there is no attempt wrapper in the build path.

Each `BuildUnit` is resolved by `unitFromModule`, which calls `FindFramework` on the
module's `framework` name and stores the resolved `Framework` in `BuildUnit.Framework`
(architecture's "unit carries the resolved framework, not a name"). The engine reads
`unit.Framework`, asks it for a `Plan`, and drives the steps; the
[engine spec](engine.md) owns that execution.
