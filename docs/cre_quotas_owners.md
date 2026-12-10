## cre quotas owners

Shows workflow-owner quotas

### Synopsis

Shows the quotas that apply to each workflow owner in your on-chain registries,
and how many workflows each owner is running against their limit.

```
cre quotas owners [optional flags]
```

### Options

```
  -h, --help           help for owners
      --owner string   Show only this workflow owner address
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

