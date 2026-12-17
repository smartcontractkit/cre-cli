# Verifying a deployed workflow

`cre workflow verify` checks that source code builds to the workflow that is deployed:

```
git clone <repo> source
git -C source checkout --detach <commit>
cd source
cre workflow verify ./<workflow-dir> --workflow-id <deployed-workflow-id>
```

It fetches the deployed hash, builds the folder, compares the two and prints the commit it built.
The exit code is non-zero when the hashes differ. A checkout with uncommitted changes is flagged.

## Why it refuses to build by default

Building runs code from the repository you cloned. If that repository is not yours, building it
means running someone else's code on your machine. `verify` therefore refuses, with an error that
says why, when the build would execute:

| Workflow | Refused when |
|---|---|
| WASM | Always: the build is `make build`, which runs the repository's Makefile. |
| TypeScript | The nearest `package.json` defines `preinstall`, `install`, `postinstall`, `prepublish`, `preprepare`, `prepare` or `postprepare`, or lists `trustedDependencies`. |
| Go | Never. `go build` does not run repository scripts. |

The check runs before anything is fetched or built. Pass `--allow-scripts` to build anyway, and
only for code you have read or inside an isolated environment.

## TypeScript installs

`verify` installs dependencies with `bun install --ignore-scripts`, and adds `--frozen-lockfile`
when `bun.lock` or `bun.lockb` is present. With `--allow-scripts` the install runs normally.

Without scripts, a package that downloads or compiles a native binary in its install step has no
binary, and the build fails. This is the usual failure; the fix is to review the package and
re-run with `--allow-scripts` in an isolated environment.

## Running with `--allow-scripts` safely

Run it in a disposable container with no credentials: no `.env`, no `~/.cre`, no cloud or SSH
credentials mounted, and no network once the repository and dependencies are fetched. The pinned
verification image is not published yet; its digest will be listed here when it is.
