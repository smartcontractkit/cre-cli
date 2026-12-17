## cre workflow verify

Verifies that a workflow folder builds to the deployed workflow hash

### Synopsis

Fetches the deployed workflow hash for --workflow-id, builds the workflow in the folder, compares the hashes and prints the commit it built.

Building runs repository-controlled code, so by default verify refuses to run a `make build`
or package lifecycle scripts (preinstall, postinstall, prepare, trustedDependencies). TypeScript
dependencies are installed with `bun install --ignore-scripts`. Pass --allow-scripts only for
code you have read, ideally in a disposable container with no credentials (see docs/guides/verification.md).

```
cre workflow verify <workflow-folder-path> [optional flags]
```

### Examples

```
  cre workflow verify ./my-workflow --workflow-id 00ab...ef
  cre workflow verify ./my-workflow --workflow-id 00ab...ef --allow-scripts
```

### Options

```
      --allow-scripts        Allow the build to run make build and package scripts (only for code you have read, ideally in a disposable container)
      --config string        Override the config file path from workflow.yaml
  -h, --help                 help for verify
      --no-minify            Disable JS minification for TypeScript workflow builds
      --skip-type-checks     Skip TypeScript project typecheck during compilation
      --workflow-id string   Deployed workflow ID (64-character hex hash) to verify against
```

### Options inherited from parent commands

```
      --allow-insecure-rpc     Allow non-localhost HTTP RPC URLs (insecure)
      --allow-unknown-chains   Skip chain-name validation against the chain-selectors registry (for experimental chains)
  -e, --env string             Path to .env file which contains sensitive info
      --non-interactive        Fail instead of prompting; requires all inputs via flags
  -R, --project-root string    Path to the project root
  -E, --public-env string      Path to .env.public file which contains shared, non-sensitive build config
  -T, --target string          Use target settings from YAML config
  -v, --verbose                Run command in VERBOSE mode
```

### SEE ALSO

* [cre workflow](cre_workflow.md)	 - Manages workflows

