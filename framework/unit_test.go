package framework

import (
	"runtime"
	"sort"
	"testing"
	"time"

	r "github.com/stretchr/testify/require"
	"platform.prodigy9.co/conf"
	"platform.prodigy9.co/internal/timeouts"
)

func unitsTestModel() *conf.Model {
	return &conf.Model{
		ConfigDir: "/repo",
		Modules: map[string]*conf.Module{
			"api": {WorkDir: "api", Framework: "go/basic"},
			"web": {WorkDir: "web", Framework: "go/basic"},
		},
	}
}

// TestUnitsWritesArch pins the arch contract: Units takes the arch its caller already
// resolved and stamps it on every unit, so the engine reads a field rather than being
// told a platform through call arguments.
func TestUnitsWritesArch(t *testing.T) {
	units, err := Units(unitsTestModel(), nil, "amd64", "")
	r.NoError(t, err)
	r.Len(t, units, 2)

	for _, unit := range units {
		r.Equal(t, "linux/amd64", unit.Arch)
	}
}

func TestUnitsSelectsModules(t *testing.T) {
	cfg := unitsTestModel()

	all, err := Units(cfg, nil, "auto", "")
	r.NoError(t, err)
	r.ElementsMatch(t, []string{"api", "web"}, unitNames(all))

	some, err := Units(cfg, []string{"web"}, "auto", "")
	r.NoError(t, err)
	r.Equal(t, []string{"web"}, unitNames(some))
}

func TestUnitsRejectsUnknownModule(t *testing.T) {
	units, err := Units(unitsTestModel(), []string{"nope"}, "auto", "")
	r.ErrorIs(t, err, ErrBadModule)
	r.Nil(t, units)
}

// TestUnitsTimeout pins who owns the step budget (docs/spec/frameworks.md, "Intended
// catalog changes"): a module's own timeout wins, and a module that sets none gets its
// framework's default — 5m for pnpm, 1m for the rest.
func TestUnitsTimeout(t *testing.T) {
	cfg := &conf.Model{
		ConfigDir: "/repo",
		Modules: map[string]*conf.Module{
			"api":  {Framework: "go/basic"},
			"web":  {Framework: "pnpm/basic"},
			"site": {Framework: "pnpm/static"},
			"slow": {Framework: "go/basic", Timeout: timeouts.From(3 * time.Minute)},
		},
	}

	units, err := Units(cfg, nil, "auto", "")
	r.NoError(t, err)

	got := map[string]time.Duration{}
	for _, unit := range units {
		got[unit.Name] = unit.Timeout
	}
	r.Equal(t, map[string]time.Duration{
		"api":  1 * time.Minute,
		"web":  5 * time.Minute,
		"site": 5 * time.Minute,
		"slow": 3 * time.Minute,
	}, got)
}

func unitNames(units []*BuildUnit) []string {
	var names []string
	for _, unit := range units {
		names = append(names, unit.Name)
	}
	sort.Strings(names)
	return names
}

func TestResolveArch(t *testing.T) {
	host := "linux/" + runtime.GOARCH

	// "auto" tracks the host arch — fast native local builds.
	r.Equal(t, host, resolveArch("auto"))
	r.Equal(t, host, resolveArch("AUTO"))

	// a bare arch becomes linux/<arch> — these containers are always linux, so a
	// publish build pins amd64 to match the servers regardless of the build host.
	r.Equal(t, "linux/amd64", resolveArch("amd64"))
	r.Equal(t, "linux/arm64", resolveArch("arm64"))

	// a full platform string (the deprecated `platform` key / PLATFORM env) is
	// honored verbatim.
	r.Equal(t, "linux/amd64", resolveArch("linux/amd64"))
}

// TestBuildUnitRepositoryURL pins the GitHub package-linkage contract: the
// org.opencontainers.image.source value must be the https URL form — the scheme-less
// platform.toml repository does not link, and an unlinked package silently never routes
// registry_package webhook events (repo webhooks stay green with zero deliveries).
func TestBuildUnitRepositoryURL(t *testing.T) {
	unit := &BuildUnit{Repository: "github.com/prod9/infra"}
	r.Equal(t, "https://github.com/prod9/infra", unit.RepositoryURL())
}
