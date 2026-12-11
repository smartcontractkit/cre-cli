## cre quotas

Shows your organization's service quotas and usage

### Synopsis

Shows how much of your organization's service quotas you are using.

The default view covers organization, registry, and workflow-owner quotas. Use a
subcommand to show one scope.

Run `cre registry list` to see the registry IDs.

To request a higher limit, see https://docs.chain.link/cre/service-quotas#quota-increases.

```
cre quotas [optional flags]
```

### Options

```
  -h, --help            help for quotas
      --json            Output as JSON (shorthand for --output=json)
      --output string   Output format: "json" prints the quotas as JSON to stdout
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

* [cre](cre.md)	 - CRE CLI tool
* [cre quotas org](cre_quotas_org.md)	 - Shows organization-level quotas
* [cre quotas owners](cre_quotas_owners.md)	 - Shows workflow-owner quotas
* [cre quotas registry](cre_quotas_registry.md)	 - Shows registry quotas

