---
"cre-cli": patch
---

Fix `workflow simulate --limits none` intermittently growing to several GB of memory and being OOM-killed. `none` set the per-execution user log event limit to MaxInt32, and the workflow engine sizes its user log channel from that limit, preallocating a 16 GiB buffer at trigger subscription and again per execution. `none` now uses a log event limit of 100,000.
