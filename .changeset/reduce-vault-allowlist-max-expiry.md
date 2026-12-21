---
"cre-cli": patch
---

Lower the maximum `cre secrets --timeout` from 7 days to 2 days (168h → 48h) to match the WorkflowRegistry `maxExpiryLen` cap on CRE prod. The default timeout remains 48h.
