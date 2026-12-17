package common

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"

	"github.com/smartcontractkit/cre-cli/internal/constants"
)

// ErrScriptsNotAllowed is returned when a build would execute repository-controlled
// scripts (Makefile targets or package lifecycle scripts) and the caller has not opted in.
var ErrScriptsNotAllowed = errors.New("build would run repository scripts")

// AllowScriptsCLIFlag is the Cobra flag that opts in to running build scripts.
const AllowScriptsCLIFlag = "allow-scripts"

// npmLifecycleScripts are the root-package scripts that bun/npm run during `install`.
var npmLifecycleScripts = []string{
	"preinstall", "install", "postinstall",
	"prepublish", "preprepare", "prepare", "postprepare",
	// Not a lifecycle script, but the build runs `bun cre-compile`, and bun runs a package.json
	// script of that name before it looks for the installed binary.
	"cre-compile",
}

// CheckBuildScripts returns an error wrapping ErrScriptsNotAllowed when building the workflow
// rooted at workflowRoot would execute repository-controlled code: a Makefile build for WASM
// workflows, or, for TypeScript workflows, package scripts, trusted dependencies or a bunfig.toml
// (which can preload code into every `bun run`, including the compiler).
//
// For TypeScript it inspects every directory from workflowRoot up to the enclosing git root, so
// the result does not depend on which package.json or bunfig.toml bun ends up reading (bun
// resolves workspaces by walking up). Without a git root only workflowRoot itself is inspected.
func CheckBuildScripts(workflowRoot, language string) error {
	switch language {
	case constants.WorkflowLanguageWasm:
		return fmt.Errorf("%w: this workflow builds with `make build`, which executes the repository's Makefile.\n"+
			"A third-party Makefile can run arbitrary commands on your machine. "+
			"Review it, then re-run with --%s (only for code you have read, ideally in a disposable container with no credentials)",
			ErrScriptsNotAllowed, AllowScriptsCLIFlag)
	case constants.WorkflowLanguageTypeScript:
		found, err := tsBuildHooks(workflowRoot)
		if err != nil {
			return err
		}
		if len(found) > 0 {
			return fmt.Errorf("%w: the project defines things the build would run (%s).\n"+
				"Installing dependencies or building would execute them. Review them, then re-run with --%s "+
				"(only for code you have read, ideally in a disposable container with no credentials)",
				ErrScriptsNotAllowed, strings.Join(found, ", "), AllowScriptsCLIFlag)
		}
	}
	return nil
}

// tsBuildHooks lists build-time code hooks in root and its ancestors up to the git root.
func tsBuildHooks(root string) ([]string, error) {
	dirs, err := dirsUpToGitRoot(root)
	if err != nil {
		return nil, err
	}
	var found []string
	for _, dir := range dirs {
		hooks, err := packageHooks(filepath.Join(dir, "package.json"))
		if err != nil {
			return nil, err
		}
		found = append(found, hooks...)
		if _, err := os.Stat(filepath.Join(dir, "bunfig.toml")); err == nil {
			found = append(found, filepath.Join(dir, "bunfig.toml"))
		}
	}
	sort.Strings(found)
	return found, nil
}

// packageHooks lists lifecycle scripts, the cre-compile script and trustedDependencies in one
// package.json. A missing file has none.
func packageHooks(pkgPath string) ([]string, error) {
	raw, err := os.ReadFile(pkgPath)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", pkgPath, err)
	}
	var pkg struct {
		Scripts             map[string]string `json:"scripts"`
		TrustedDependencies []string          `json:"trustedDependencies"`
	}
	if err := json.Unmarshal(raw, &pkg); err != nil {
		return nil, fmt.Errorf("parse %s: %w", pkgPath, err)
	}
	var found []string
	for _, name := range npmLifecycleScripts {
		if _, ok := pkg.Scripts[name]; ok {
			found = append(found, "package.json:"+name)
		}
	}
	if len(pkg.TrustedDependencies) > 0 {
		found = append(found, "package.json:trustedDependencies")
	}
	return found, nil
}

// dirsUpToGitRoot returns dir and each ancestor up to and including the first one that contains
// .git. When there is no such ancestor it returns only dir, so the search never wanders into
// unrelated parents such as the user's home directory.
func dirsUpToGitRoot(dir string) ([]string, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	var dirs []string
	for cur := abs; ; cur = filepath.Dir(cur) {
		dirs = append(dirs, cur)
		if _, err := os.Stat(filepath.Join(cur, ".git")); err == nil {
			return dirs, nil
		}
		if filepath.Dir(cur) == cur {
			return []string{abs}, nil
		}
	}
}

// InstallTSDependencies runs `bun install` for the TypeScript project at dir. Lifecycle scripts
// are skipped (--ignore-scripts) unless allowScripts is true. A committed lockfile is enforced.
func InstallTSDependencies(ctx context.Context, dir string, allowScripts bool) error {
	if err := EnsureTool("bun"); err != nil {
		return errors.New("bun is required for TypeScript workflows but was not found in PATH; install from https://bun.com/docs/installation")
	}
	args := []string{"install"}
	if !allowScripts {
		args = append(args, "--ignore-scripts")
	}
	for _, lock := range []string{"bun.lock", "bun.lockb"} {
		if _, err := os.Stat(filepath.Join(dir, lock)); err == nil {
			args = append(args, "--frozen-lockfile")
			break
		}
	}
	cmd := exec.CommandContext(ctx, "bun", args...)
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("bun %s failed: %w\n%s", strings.Join(args, " "), err, strings.TrimSpace(string(out)))
	}
	return nil
}
