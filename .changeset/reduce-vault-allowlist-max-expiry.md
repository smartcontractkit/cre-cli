---
"cre-cli": patch
---

Lower the default and maximum `cre secrets --timeout` to 47h45m (previously 48h default, 168h maximum). WorkflowRegistry on CRE prod caps expiry at 48h relative to the block timestamp, so requesting the full 48h reverts with `InvalidExpiryTimestamp`.
