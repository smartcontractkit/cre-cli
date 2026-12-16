---
"cre-cli": minor
---

`cre workflow simulate` now returns workflow execution metadata to workflows (`cre.ExecutionMetadata` in Go, `executionMetadata` in TypeScript). The engine only sends the metadata while its `FeatureExecutionMetadataActivePeriod` window is open, and the default window is closed, so workflows previously read empty values in simulation. The simulator opens the window. Values are placeholders with the same type and structure as production: workflow ID `1111…1111`, owner `aaaa…aaaa`, an engine-generated execution ID, DON ID 1 and F 0.
