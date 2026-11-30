---
"cre-cli": minor
---

Add `cre quotas`, `cre quotas org`, `cre quotas registry`, and `cre quotas owners`, which show how much of your organization's service quotas you are using. `cre quotas registry` shows active workflows per DON family for every registry, and `cre quotas owners` shows active workflows per linked owner. Supports `--json`. If part of the quotas cannot be read, the rest is still shown with a warning. `cre registry list` now points to `cre quotas`.
