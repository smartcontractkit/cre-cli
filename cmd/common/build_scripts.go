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
// workflows, or lifecycle scripts / trusted dependencies for TypeScript workflows.
func CheckBuildScripts(workflowRoot, language string) error {
	switch language {
	case constants.WorkflowLanguageWasm:
		return fmt.Errorf("%w: this workflow builds with `make build`, which executes the repository's Makefile.\n"+
			"A third-party Makefile can run arbitrary commands on your machine. "+
			"Review it, then re-run with --%s (ideally inside the pinned verification container)",
			ErrScriptsNotAllowed, AllowScriptsCLIFlag)
	case constants.WorkflowLanguageTypeScript:
		found, err := packageScripts(workflowRoot)
		if err != nil {
			return err
		}
		if len(found) > 0 {
			return fmt.Errorf("%w: package.json defines scripts the build would run (%s).\n"+
				"Installing dependencies or building would execute them. Review them, then re-run with --%s "+
				"(ideally inside the pinned verification container)",
				ErrScriptsNotAllowed, strings.Join(found, ", "), AllowScriptsCLIFlag)
		}
	}
	return nil
}

// packageScripts lists lifecycle scripts and trustedDependencies in the nearest package.json.
func packageScripts(dir string) ([]string, error) {
	pkgPath, err := findUp(dir, "package.json")
	if err != nil {
		return nil, nil // no package.json: nothing to run
	}
	raw, err := os.ReadFile(pkgPath)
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
			found = append(found, name)
		}
	}
	if len(pkg.TrustedDependencies) > 0 {
		found = append(found, "trustedDependencies")
	}
	sort.Strings(found)
	return found, nil
}

func findUp(dir, name string) (string, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return "", err
	}
	for {
		p := filepath.Join(abs, name)
		if _, err := os.Stat(p); err == nil {
			return p, nil
		}
		parent := filepath.Dir(abs)
		if parent == abs {
			return "", os.ErrNotExist
		}
		abs = parent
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
