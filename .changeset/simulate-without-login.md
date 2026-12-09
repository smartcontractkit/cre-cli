---
"cre-cli": minor
---

`workflow simulate` no longer requires a CRE login or `CRE_API_KEY`. The simulation runs entirely on the local machine, so CI runners and test sandboxes can run it without an org API key. `--broadcast` sends real transactions and still requires a login.

A local simulation no longer resolves the `deployment-registry` set in `workflow.yaml`, so an unknown registry ID is reported by `workflow deploy` or `simulate --broadcast` instead. Broadcasting is now enabled only by the `--broadcast` flag: a `BROADCAST` environment variable or a `broadcast` key in project or workflow settings no longer turns it on.
