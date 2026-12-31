package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"golang.org/x/mod/modfile"
	"golang.org/x/mod/module"
)

type goListModule struct {
	Path    string        `json:"Path"`
	Version string        `json:"Version"`
	Main    bool          `json:"Main"`
	Replace *goListModule `json:"Replace"`
}

// moduleGraphEnv disables workspace mode so a committed go.work does not turn
// in-repository replaced modules into main modules.
func moduleGraphEnv() []string {
	return append(passthroughEnv(), "GOWORK=off")
}

// architectureEnv is moduleGraphEnv for a build on linux/arch, with the same
// settings as go-rpm-macros.
func architectureEnv(arch string) []string {
	return append(moduleGraphEnv(), "GOOS=linux", "GOARCH="+arch, "CGO_ENABLED=1")
}

type moduleReplacements struct {
	// applied holds the replacement paths that imports were mapped to.
	applied map[string]bool
	// owners holds the module path of every import outside the root module.
	owners           map[string]string
	replacements     map[string]string // supported replacement target module paths
	unsupported      map[string]error  // why a replacement cannot be represented
	replacementPaths []string          // paths that may affect packages with unknown ownership
}

// loadModuleReplacements resolves the active replace directives of the go.mod
// in repoDir against the module graph when that go.mod declares modulePath and
// contains replace directives. Otherwise, including when go.mod is missing, it
// returns (nil, nil).
func loadModuleReplacements(repoDir, modulePath string) (*moduleReplacements, error) {
	gomodPath := filepath.Join(repoDir, "go.mod")
	data, err := os.ReadFile(gomodPath)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read go.mod: %w", err)
	}
	gomod, err := modfile.Parse(gomodPath, data, nil)
	if err != nil {
		return nil, fmt.Errorf("parse go.mod: %w", err)
	}
	if len(gomod.Replace) == 0 {
		return nil, nil
	}
	if gomod.Module == nil || gomod.Module.Mod.Path != modulePath {
		log.Printf("WARNING: go.mod in repository root declares module %q, not %q; skipping replace resolution", modfile.ModulePath(data), modulePath)
		return nil, nil
	}

	cmd := exec.Command("go", "list", "-e", "-m", "-mod=readonly", "-json", "all")
	cmd.Dir = repoDir
	cmd.Env = moduleGraphEnv()
	cmd.Stderr = os.Stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("resolve module replacements: %w", err)
	}

	g := &moduleReplacements{
		replacements: make(map[string]string),
		unsupported:  make(map[string]error),
	}
	selected := make(map[string]bool)
	dec := json.NewDecoder(bytes.NewReader(out))
	// 循环 decode go list 的输出直到结束
	for {
		var mod goListModule
		err := dec.Decode(&mod)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("decode go list -m output: %w", err)
		}
		if mod.Main {
			continue
		}
		selected[mod.Path] = true
		// A version-only replacement (X => X vN) is kept as well, so that the
		// module keeps its own exact capability.
		if mod.Replace == nil {
			continue
		}
		g.replacementPaths = append(g.replacementPaths, mod.Path)
		if mod.Replace.Version == "" {
			g.unsupported[mod.Path] = fmt.Errorf("unsupported replace %s => %s: local path replacements are not supported", mod.Path, mod.Replace.Path)
			continue
		}
		if err := module.Check(mod.Replace.Path, mod.Replace.Version); err != nil || module.CanonicalVersion(mod.Replace.Version) != mod.Replace.Version {
			g.unsupported[mod.Path] = fmt.Errorf("unsupported replace %s => %s@%s: target must be a valid module with a canonical fixed version", mod.Path, mod.Replace.Path, mod.Replace.Version)
			continue
		}
		g.replacements[mod.Path] = mod.Replace.Path
	}

	for _, r := range gomod.Replace {
		if !selected[r.Old.Path] && !slices.Contains(g.replacementPaths, r.Old.Path) {
			g.replacementPaths = append(g.replacementPaths, r.Old.Path)
		}
	}
	return g, nil
}

// hasReplacedAncestor reports whether a module whose path is a prefix of
// modPath is replaced. A nested module below it is released on its own, so its
// capability must not be truncated to the replaced parent path.
func (g *moduleReplacements) hasReplacedAncestor(modPath string) bool {
	for oldMod := range g.replacements {
		if strings.HasPrefix(modPath, oldMod+"/") {
			return true
		}
	}
	return false
}

// applyToDependencies maps imported packages to the module that really
// provides them. Imports of packages owned by replaced modules are mapped to
// the replacement module paths; imports of independently released nested
// modules (same import path prefix as root, different module) are kept as
// external dependencies. Both are recorded in exactModules, because their
// capability path is not the first three path elements. It fails when the
// owner of a package that may be internal or replaced cannot be determined.
// g may be nil when go.mod has no replace directives.
func (g *moduleReplacements) applyToDependencies(deps map[string]bool, packageOwners map[string]string, root string, exactModules map[string]bool) error {
	if len(deps) == 0 {
		return nil
	}
	if g == nil {
		g = &moduleReplacements{}
	}
	mapped := make(map[string]bool, len(deps))
	if g.owners == nil {
		g.owners = make(map[string]string)
	}
	for dep := range deps {
		imported := dep
		dep = moduleSelectionCanonicalImportPath(dep)
		owner := packageOwners[dep]
		if owner == root {
			continue
		}
		g.owners[imported] = owner
		if owner != "" {
			if err := g.unsupported[owner]; err != nil {
				return fmt.Errorf("imported package %q: %w", dep, err)
			}
			if repl, ok := g.replacements[owner]; ok {
				mapped[repl] = true
				exactModules[repl] = true
				if g.applied == nil {
					g.applied = make(map[string]bool)
				}
				g.applied[repl] = true
				continue
			}
			if g.hasReplacedAncestor(owner) {
				mapped[owner] = true
				exactModules[owner] = true
				continue
			}
			if importWithin(dep, root) {
				// A nested module released on its own: the import path prefix
				// matches the root module, but the package is not part of it.
				mapped[owner] = true
				exactModules[owner] = true
				continue
			}
		} else {
			for _, rPath := range g.replacementPaths {
				if importWithin(dep, rPath) {
					return fmt.Errorf("cannot determine module ownership of imported package %q to apply replace for %q", dep, rPath)
				}
			}
			// Never drop a dependency just because of its import path prefix.
			if importWithin(dep, root) {
				return fmt.Errorf("cannot determine whether imported package %q belongs to module %q or to a separately released nested module", dep, root)
			}
		}
		if !shouldIgnoreGoDependency(dep, "") {
			mapped[dep] = true
		}
	}
	clear(deps)
	for dep := range mapped {
		deps[dep] = true
	}
	return nil
}

// originalImports returns regular expressions for the end of "go(" capabilities
// that go-rpm-macros generates from imports of modules replaced by another
// module. An expression covers the whole module unless other modules, root
// included, have paths below it; then it covers only the imported packages.
func (g *moduleReplacements) originalImports(root string) []string {
	if g == nil {
		return nil
	}
	set := make(map[string]bool)
	for dep, owner := range g.owners {
		if repl, ok := g.replacements[owner]; !ok || repl == owner {
			continue
		}
		shared := importWithin(root, owner)
		for other, otherOwner := range g.owners {
			shared = shared || otherOwner != owner && importWithin(other, owner)
		}
		if shared {
			set[capabilityRegexp(dep)+"[)]"] = true
		} else {
			set[capabilityRegexp(owner)+"[/)]"] = true
		}
	}
	return slices.Sorted(maps.Keys(set))
}

// capabilityRegexp quotes an import path with bracket expressions, because RPM
// macros consume backslashes.
func capabilityRegexp(importPath string) string {
	return strings.NewReplacer(".", "[.]", "+", "[+]").Replace(importPath)
}

// resolveRootPrefixOwners asks the Go command which module provides each
// import whose path starts with the root module path on arch. It is only needed
// when go.mod has no replace directives (otherwise the -deps listing already
// holds the owners), and it keeps ordinary projects, with no such imports, from
// running any extra command.
func resolveRootPrefixOwners(repoDir, root, arch string, deps ...map[string]bool) (map[string]string, error) {
	seen := make(map[string]bool)
	var candidates []string
	for _, set := range deps {
		for dep := range set {
			dep = moduleSelectionCanonicalImportPath(dep)
			if importWithin(dep, root) && !seen[dep] {
				seen[dep] = true
				candidates = append(candidates, dep)
			}
		}
	}
	owners := make(map[string]string)
	if len(candidates) == 0 {
		return owners, nil
	}
	slices.Sort(candidates)
	cmd := exec.Command("go", append([]string{"list", "-e", "-json", "--"}, candidates...)...)
	cmd.Dir = repoDir
	cmd.Env = architectureEnv(arch)
	cmd.Stderr = os.Stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("resolve module ownership of imports below %q: %w", root, err)
	}
	dec := json.NewDecoder(bytes.NewReader(out))
	for {
		var pkg goListPackage
		err := dec.Decode(&pkg)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("decode go list ownership output: %w", err)
		}
		// Packages that failed to load keep an empty owner, so that
		// applyToDependencies reports them instead of dropping them.
		if pkg.Module != nil && pkg.Error == nil {
			owners[pkg.ImportPath] = pkg.Module.Path
		}
	}
	return owners, nil
}
