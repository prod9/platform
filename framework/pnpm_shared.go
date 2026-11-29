package framework

import (
	"os"
	"path/filepath"
	"strings"
	"time"

	"dagger.io/dagger"
)

const defaultNodeBin = "/usr/local/bin/node" // run command for non-static pnpm builds

// nodeInstallScript installs the Node runtime pnpm rides on: node-build from its default
// branch, which carries the newest Node definitions, then the version in $1 into
// /usr/local, the FHS prefix, because node-build has no default destination.
var nodeInstallScript = strings.TrimSpace(`
set -xe
git clone --depth 1 https://github.com/nodenv/node-build.git /tmp/node-build
PREFIX=/usr/local /tmp/node-build/install.sh
rm -rf /tmp/node-build
node-build "$1" /usr/local
`)

// pnpmTimeout is the pnpm frameworks' per-step budget: provisioning Node and a full
// dependency install outrun the standard minute. Embed it to satisfy DefaultTimeout.
type pnpmTimeout struct{}

func (pnpmTimeout) DefaultTimeout() time.Duration { return 5 * time.Minute }

// readNodeVersion is the exact Node version the repo commits in .node-version. node-build
// does not read the file itself (only nodenv does), and a repo without one is not built.
func readNodeVersion(workdir string) (string, error) {
	buf, err := os.ReadFile(filepath.Join(workdir, ".node-version"))
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(buf)), nil
}

// withPNPM provisions pnpm — the runtime beneath it via node-build at the repo's own
// version, then corepack, which is how pnpm itself arrives. No version is ours to name:
// corepack follows its own latest, and corepack resolves pnpm from the repo's own
// packageManager field — a repo that declares none is not built. Node 25 and later ship
// no corepack, so it comes from npm rather than with Node (docs/spec/frameworks.md).
func withPNPM(base *dagger.Container, nodeVersion string) *dagger.Container {
	return base.
		WithNewFile("/install-node.sh", nodeInstallScript).
		WithExec([]string{"/usr/bin/bash", "/install-node.sh", nodeVersion}).
		WithExec([]string{"npm", "install", "--global", "corepack"}).
		WithExec([]string{"corepack", "enable", "pnpm"})
}

// withPNPMPkgCache mounts the persistent pnpm store so pulls survive across builds.
func withPNPMPkgCache(client *dagger.Client, base *dagger.Container) *dagger.Container {
	cache := client.CacheVolume("platform-pnpm-cache")
	return base.WithMountedCache("/root/.local/share/pnpm", cache)
}

// withPNPMDeps installs from the manifests alone, copied ahead of the source so the layer
// keys on them and survives every source edit. The include filter copies whichever the
// repo actually has, so a project with no pnpm-workspace.yaml is unaffected — and that
// file must be in the list, because from pnpm v10 it holds every non-auth setting,
// including the allowBuilds approvals that let a dependency run its install scripts. Drop
// it and the repo's committed approvals never reach the container, so those dependencies
// silently go unbuilt.
func withPNPMDeps(base *dagger.Container, host *dagger.Directory) *dagger.Container {
	return base.
		WithWorkdir(SrcDir).
		WithDirectory(".", host, dagger.ContainerWithDirectoryOpts{
			Include: []string{
				"package.json",
				"pnpm-lock.yaml",
				"pnpm-workspace.yaml",
			},
		}).
		WithExec([]string{"pnpm", "i"})
}

// withPNPMTest copies the source and runs the repo's own test script, the community's
// command; --if-present lets a package with no test script pass, as go test does over a
// package with no test files (docs/spec/frameworks.md, "Test-in-build is a hard gate").
func withPNPMTest(base *dagger.Container, host *dagger.Directory) *dagger.Container {
	return base.
		WithDirectory(".", host).
		WithExec([]string{"pnpm", "run", "--if-present", "test"})
}
