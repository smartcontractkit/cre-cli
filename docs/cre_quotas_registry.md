## cre quotas registry

Shows registry quotas

### Synopsis

Shows, for each workflow registry available to your organization, how many
workflows are active against the limit of each DON family.

Pass a registry ID from `cre registry list` to show a single registry.

```
cre quotas registry [registry-id] [flags]
```

### Examples

```
  cre quotas registry
  cre quotas registry private
  cre quotas registry --json
```

### Options

```
  -h, --help   help for registry
```

### Options inherited from parent commands

```
      --allow-insecure-rpc     Allow non-localhost HTTP RPC URLs (insecure)
      --allow-unknown-chains   Skip chain-name validation against the chain-selectors registry (for experimental chains)
  -e, --env string             Path to .env file which contains sensitive info
      --json                   Output as JSON (shorthand for --output=json)
      --non-interactive        Fail instead of prompting; requires all inputs via flags
      --output string          Output format: "json" prints the quotas as JSON to stdout
  -R, --project-root string    Path to the project root
  -E, --public-env string      Path to .env.public file which contains shared, non-sensitive build config
  -T, --target string          Use target settings from YAML config
  -v, --verbose                Run command in VERBOSE mode
```

### SEE ALSO

* [cre quotas](cre_quotas.md)	 - Shows your organization's service quotas and usage

