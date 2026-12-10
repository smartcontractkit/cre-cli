---
"cre-cli": minor
---

Add `--no-minify` to `workflow build`, `workflow simulate`, `workflow deploy`, and `workflow hash`. The flag passes `--no-minify` to `cre-compile` for TypeScript workflows, which keeps the generated JavaScript readable and byte-stable instead of minifying it by default.

Bump `@chainlink/cre-sdk` in the TypeScript workflow template to `^1.24.0`, which adds the `--no-minify` support that the flag relies on.
