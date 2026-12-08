---
"cre-cli": minor
---

Support `--listen` for Solana log triggers in `workflow simulate`. The simulator follows the trigger's program with `getSignaturesForAddress` at confirmed commitment, starting from its newest transaction, and runs the workflow once for each new event that comes from the trigger's `Address` and carries the Anchor discriminator of its `EventName` (sent through the CPI named by `CpiFilterConfig`, when set). Failed transactions are skipped, no event runs twice, and `LogTrigger.EventRateLimit` applies. Each event's `LogIndex` is its `--solana-event-index`, and the simulator prints the `--solana-tx-sig <signature> --solana-event-index <n>` command that replays it. `--listen` cannot be combined with `--solana-tx-sig`, and triggers with `Subkeys` filters are not supported in `--listen` mode yet.
