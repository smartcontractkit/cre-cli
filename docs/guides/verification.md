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
| TypeScript | Any `package.json` from the workflow folder up to the git root defines `preinstall`, `install`, `postinstall`, `prepublish`, `preprepare`, `prepare` or `postprepare`, defines a `cre-compile` script (bun runs it in place of the compiler), or lists `trustedDependencies`; or a `bunfig.toml` exists there (it can preload code into every `bun run`, including the compiler). | |
| Go | Not refused: `go build` does not run repository scripts. See the note below about the environment. |

This guards the build step only. The CLI still loads the repository's `.env` and `.env.public` into its environment before it runs (as it does for every command), so a hostile repository can still influence build tools through variables such as `GOFLAGS` or `PATH`. Treat a repository you do not trust as unsafe to verify outside the container, even for Go.

The check runs before anything is fetched or built. Pass `--allow-scripts` to build anyway, and
only for code you have read, and ideally in a disposable container with no credentials.

## TypeScript installs

`verify` installs dependencies with `bun install --ignore-scripts`, and adds `--frozen-lockfile`
when `bun.lock` or `bun.lockb` is present. With `--allow-scripts` the install runs normally.

Without scripts, a package that downloads or compiles a native binary in its install step has no
binary, and the build fails. This is the usual failure; the fix is to review the package and
re-run with `--allow-scripts` in an isolated environment.

## Running with `--allow-scripts`

Only use it on code you have read. A WASM workflow built with `make` cannot be verified without it.
For anything you do not fully trust, run in a disposable container with no credentials: no `.env`,
no `~/.cre`, no cloud or SSH credentials mounted, and no network once the repository and
dependencies are fetched.

A pinned, published verification image is planned and does not exist yet. Until it does, this
guide cannot give a digest and users must set up such a container themselves.
