---
"cre-cli": minor
---

`cre workflow simulate` now provides execution metadata (workflow ID, owner, execution ID, DON ID and F) to Go workflows through `cre.ExecutionMetadata`. Previously the values were empty in simulation.
