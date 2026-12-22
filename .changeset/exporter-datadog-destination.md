---
"cre-cli": minor
---

Add `cre exporter datadog get|set|enable|disable` to configure the Datadog destination that workflow execution events are exported to. The command group is hidden until the platform API is generally available. The Datadog API key is read from stdin with `--api-key-stdin`, else `CRE_DATADOG_API_KEY`, else a hidden prompt, and is never accepted as a flag value, shown, or logged.
