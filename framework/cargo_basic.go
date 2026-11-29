package framework

import (
	"context"
	"strings"

	"dagger.io/dagger"
	"fx.prodigy9.co/errutil"
	"platform.prodigy9.co/framework/scaffold"
)

// cargoHome is where rustup puts Cargo by default when installing as root; rustup itself,
// cargo and rustc land in its bin (docs/spec/frameworks.md, "Toolchains install at their
// own default paths").
const cargoHome = "/root/.cargo"

// rustupInstallScript installs rustup from its own installer at its default homes, with
// stable as the default toolchain; a package's rust-toolchain file overrides it in deps.
var rustupInstallScript = strings.TrimSpace(`
set -xe
curl --proto '=https' --tlsv1.2 -sSf https://sh.rustup.rs | \
	sh -s -- -y --no-modify-path --profile minimal --default-toolchain stable
`)

type CargoBasic struct {
	noScaffoldVars
	noVendors
	standardTimeout
}

var _ Framework = CargoBasic{}

func (CargoBasic) Name() string   { return "cargo/basic" }
func (CargoBasic) Layout() Layout { return LayoutBasic }

func (CargoBasic) Discover(wd string) bool {
	return hasFile(wd, "Cargo.toml")
}

func (fw CargoBasic) Scaffold(ctx context.Context, wd string, _ scaffold.Env, _ map[string]string) (scaffold.Spec, error) {
	return scaffold.Spec{Module: defaultModule(fw, wd)}, nil
}

func (CargoBasic) Plan(*BuildUnit) []Step {
	return []Step{StepBase, StepDeps, StepTest, StepBuild, StepBuildRunner}
}

func (CargoBasic) Execute(ctx context.Context, client *dagger.Client, unit *BuildUnit, step Step, in *dagger.Container) (container *dagger.Container, err error) {
	defer errutil.Wrap("cargo/basic", &err)

	host := unitHost(client, unit)
	bin := commandName(unit, unit.Name)

	switch step {
	case StepBase:
		builder := BaseImageForUnit(client, unit)
		builder = withBuildPkgs(builder).
			WithWorkdir(SrcDir)
		builder = withRustup(builder)
		builder = withCargoCache(client, builder)
		builder = withUnitEnv(builder, unit)
		return builder, nil

	case StepDeps:
		// The whole package: cargo refuses a manifest with no target, so the manifests
		// alone cannot be fetched (docs/spec/frameworks.md, stack note "Cargo").
		return in.
			WithDirectory(".", host).
			WithExec([]string{"rustup", "toolchain", "install"}).
			WithExec([]string{"cargo", "fetch", "--locked"}), nil

	case StepTest:
		return in.WithExec([]string{"cargo", "test", "--locked"}), nil

	case StepBuild:
		var repo repository
		if repo, err = findRepository(ctx, unit.WorkDir); err != nil {
			return nil, err
		}

		builder := withRepository(client, in, repo)
		builder = withBuildEnv(builder, unit, repo.revision)
		return builder.WithExec([]string{"cargo", "build", "--release", "--locked", "--bin", bin}), nil

	case StepBuildRunner:
		runner := BaseImageForUnit(client, unit)
		runner = withRunnerPkgs(runner)
		runner = withUnitEnv(runner, unit)
		runner = runner.WithFile(BinDir+"/"+bin, in.File(SrcDir+"/target/release/"+bin))
		runner = withUnitAssets(runner, in, unit)

		return withTiniStart(runner, runArgs(unit, bin)), nil

	default:
		return nil, unknownStep(step)
	}
}

// withRustup installs rustup and the stable toolchain and puts Cargo's bin on PATH.
func withRustup(base *dagger.Container) *dagger.Container {
	return base.
		WithNewFile("/install-rustup.sh", rustupInstallScript).
		WithExec([]string{"/usr/bin/bash", "/install-rustup.sh"}).
		WithEnvVariable("PATH", cargoHome+"/bin:${PATH}", dagger.ContainerWithEnvVariableOpts{Expand: true})
}

// withCargoCache mounts the persistent crate registry cache under Cargo's home, so a
// source edit never downloads the crates again.
func withCargoCache(client *dagger.Client, base *dagger.Container) *dagger.Container {
	cache := client.CacheVolume("platform-cargo-cache")
	return base.WithMountedCache(cargoHome+"/registry", cache)
}
