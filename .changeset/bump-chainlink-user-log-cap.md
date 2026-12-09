---
"cre-cli": patch
---

Fix `workflow simulate --limits none` intermittently growing to several GB of memory and being OOM-killed. The simulator's workflow engine sized its user log channel buffer directly from the log event limit, so the effectively unbounded limit used by `--limits none` preallocated a ~16 GiB buffer per trigger subscription and per execution. Bump the embedded `chainlink` engine to a version that caps that buffer. The log event limit is still enforced per log line.
