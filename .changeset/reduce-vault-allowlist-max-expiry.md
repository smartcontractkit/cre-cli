---
"cre-cli": patch
---

Lower the maximum `cre secrets --timeout` to 48h (previously 168h), matching WorkflowRegistry on CRE prod, and the default to 47h45m (previously 48h). The expiry is checked against the block timestamp, so requesting the full 48h can revert with `InvalidExpiryTimestamp`; that revert now shows a readable error instead of the raw revert data.
