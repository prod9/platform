package framework

import (
	"context"
	"strings"

	"dagger.io/dagger"
	"fx.prodigy9.co/errutil"
	"platform.prodigy9.co/framework/scaffold"
)

// uv's own default locations when it runs as root (docs/spec/frameworks.md, "Toolchains
// install at their own default paths"): the standalone installer's bin and uv's cache.
const (
	uvBinDir   = "/root/.local/bin"
	uvCacheDir = "/root/.cache/uv"
)

// uvInstallScript installs uv with Astral's standalone installer at its default location,
// leaving shell profiles alone; PATH is set on the container instead.
var uvInstallScript = strings.TrimSpace(`
set -xe
curl -LsSf https://astral.sh/uv/install.sh | env UV_NO_MODIFY_PATH=1 sh
`)

type UVBasic struct {
	noScaffoldVars
	noVendors
	standardTimeout
}

var _ Framework = UVBasic{}

func (UVBasic) Name() string   { return "uv/basic" }
func (UVBasic) Layout() Layout { return LayoutBasic }

func (UVBasic) Discover(wd string) bool {
	return hasFile(wd, "uv.lock")
}

func (fw UVBasic) Scaffold(ctx context.Context, wd string, _ scaffold.Env, _ map[string]string) (scaffold.Spec, error) {
	return scaffold.Spec{Module: defaultModule(fw, wd)}, nil
}

// Plan has no test step, since Python has no community-agreed test command, and no build
// step, since the sources are what runs (docs/spec/frameworks.md, stack note "uv").
func (UVBasic) Plan(*BuildUnit) []Step {
	return []Step{StepBase, StepDeps, StepBuildRunner}
}

// Execute works in RunDir, the base's workdir, throughout: the project runs from its own
// root, with its venv at RunDir/.venv.
func (UVBasic) Execute(ctx context.Context, client *dagger.Client, unit *BuildUnit, step Step, in *dagger.Container) (container *dagger.Container, err error) {
	defer errutil.Wrap("uv/basic", &err)

	host := unitHost(client, unit)

	switch step {
	case StepBase:
		builder := BaseImageForUnit(client, unit)
		builder = withBuildPkgs(builder)
		builder = withUV(builder)
		builder = withUVCache(client, builder)
		builder = withUnitEnv(builder, unit)
		return builder, nil

	case StepDeps:
		return in.
			WithDirectory(".", host, dagger.ContainerWithDirectoryOpts{
				Include: []string{"pyproject.toml", "uv.lock", ".python-version"},
			}).
			WithExec([]string{"uv", "sync", "--frozen", "--no-dev", "--no-install-project"}), nil

	case StepBuildRunner:
		// The runner descends from deps and keeps the build packages: a dependency built
		// from source at runtime needs them. A host .venv never replaces the one deps made.
		runner := withRunnerPkgs(in).
			WithDirectory(".", host, dagger.ContainerWithDirectoryOpts{
				Exclude: []string{".venv"},
			}).
			WithExec([]string{"uv", "sync", "--frozen", "--no-dev"})

		// No default command: a module sets cmd (docs/spec/frameworks.md, stack note "uv").
		return withTiniStart(runner, runArgs(unit, "")), nil

	default:
		return nil, unknownStep(step)
	}
}

// withUV installs uv, puts it and the project's venv on PATH, and fixes uv's environment:
// only uv-managed Pythons, bytecode compiled at install, and packages copied out of the
// mounted cache rather than linked into it.
func withUV(base *dagger.Container) *dagger.Container {
	return base.
		WithNewFile("/install-uv.sh", uvInstallScript).
		WithExec([]string{"/usr/bin/bash", "/install-uv.sh"}).
		WithEnvVariable("PATH", RunDir+"/.venv/bin:"+uvBinDir+":${PATH}", dagger.ContainerWithEnvVariableOpts{Expand: true}).
		WithEnvVariable("UV_PYTHON_PREFERENCE", "only-managed").
		WithEnvVariable("UV_COMPILE_BYTECODE", "1").
		WithEnvVariable("UV_LINK_MODE", "copy")
}

// withUVCache mounts the persistent uv cache at uv's own cache directory, so a source edit
// never downloads the packages again.
func withUVCache(client *dagger.Client, base *dagger.Container) *dagger.Container {
	cache := client.CacheVolume("platform-uv-cache")
	return base.WithMountedCache(uvCacheDir, cache)
}
