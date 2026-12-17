---
"cre-cli": minor
---

Add `cre workflow verify <workflow-folder-path> --workflow-id <id>`, which builds a workflow and compares it with the deployed workflow hash. It refuses to run `make build` or package lifecycle scripts unless `--allow-scripts` is passed, and installs TypeScript dependencies with `bun install --ignore-scripts`.
