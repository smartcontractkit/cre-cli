---
"cre-cli": minor
---

Support `--listen` for Solana log triggers in `workflow simulate`. The simulator follows the trigger's program and runs the workflow once for each new matching event, printing the `--solana-tx-sig`/`--solana-event-index` command that replays it. Triggers with `Subkeys` filters are not supported in `--listen` mode yet.
