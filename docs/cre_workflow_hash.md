## cre workflow hash

Computes and displays workflow hashes

### Synopsis

Computes the binary hash, config hash, and workflow hash for a workflow. The workflow hash uses the same algorithm as the on-chain workflow ID.

```
cre workflow hash <workflow-folder-path> [optional flags]
```

### Examples

```
  cre workflow hash ./my-workflow
  cre workflow hash ./my-workflow --public_key 0x1234...abcd
```

### Options

```
      --config string       Override the config file path from workflow.yaml
      --default-config      Use the config path from workflow.yaml settings (default behavior)
  -h, --help                help for hash
      --no-config           Hash without a config file
      --no-minify           Disable JS minification for TypeScript workflow builds (passes --no-minify to cre-compile)
      --public_key string   Owner address to use for computing the workflow hash. Required when the owner cannot be automatically derived. Auto-derivation uses workflow-owner-address/CRE_ETH_PRIVATE_KEY for on-chain or login-derived owner for off-chain. If provided, overrides the owner derived from credentials or settings.
      --skip-type-checks    Skip TypeScript project typecheck during compilation (passes --skip-type-checks to cre-compile)
      --wasm string         Path or URL to a pre-built WASM binary (skips compilation)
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

