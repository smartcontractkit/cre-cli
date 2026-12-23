# cre-cli

## 1.40.1

### Patch Changes

- [#667](https://github.com/smartcontractkit/cre-cli/pull/667) [`8c66889`](https://github.com/smartcontractkit/cre-cli/commit/8c66889fcd2192daad4da9c067dd25d518194089) Thanks [@ibrajer](https://github.com/ibrajer)! - Lower the maximum `cre secrets --timeout` to 48h (previously 168h), matching WorkflowRegistry on CRE prod, and the default to 47h45m (previously 48h). The expiry is checked against the block timestamp, so requesting the full 48h can revert with `InvalidExpiryTimestamp`; that revert now shows a readable error instead of the raw revert data.

## 1.40.0

### Minor Changes

- [#659](https://github.com/smartcontractkit/cre-cli/pull/659) [`3c55ece`](https://github.com/smartcontractkit/cre-cli/commit/3c55ecee26a9b8265de679fdef84245586b28bb2) Thanks [@Krish-vemula](https://github.com/Krish-vemula)! - Add zksync-testnet (chain 312) to the simulator's supported chains. Bump cre-sdk-go to v1.22.0, cre-sdk-go/capabilities/blockchain/evm to v1.0.0-beta.21, chain-selectors to v1.0.114 and @chainlink/cre-sdk to ^1.25.0

- [#660](https://github.com/smartcontractkit/cre-cli/pull/660) [`a137091`](https://github.com/smartcontractkit/cre-cli/commit/a137091a006638b1d3864a9134621561c005258b) Thanks [@akcll](https://github.com/akcll)! - Bump cre-sdk-go to v1.23.0, replacing the v1.22.1-capdev.1 prerelease pin, so new Go workflows and `cre generate-bindings` use the stable release. @chainlink/cre-sdk remains at ^1.25.0.

- [#648](https://github.com/smartcontractkit/cre-cli/pull/648) [`5248b66`](https://github.com/smartcontractkit/cre-cli/commit/5248b66c678c9d9cda424c01ee869cd726ab8a87) Thanks [@russell-stern](https://github.com/russell-stern)! - Add `--no-minify` to `workflow build`, `workflow simulate`, `workflow deploy`, and `workflow hash`. The flag passes `--no-minify` to `cre-compile` for TypeScript workflows, which keeps the generated JavaScript readable and byte-stable instead of minifying it by default.

  Bump `@chainlink/cre-sdk` in the TypeScript workflow template to `^1.24.0`, which adds the `--no-minify` support that the flag relies on.

- [#641](https://github.com/smartcontractkit/cre-cli/pull/641) [`2989350`](https://github.com/smartcontractkit/cre-cli/commit/2989350d1dca35d5fe80193830fac674116e6145) Thanks [@j-nowak](https://github.com/j-nowak)! - Add `cre quotas`, `cre quotas org`, `cre quotas registry`, and `cre quotas owners`, which show how much of your organization's service quotas you are using. `cre quotas registry` shows active workflows per DON family for every registry, and `cre quotas owners` shows active workflows per linked owner. Supports `--json`. If part of the quotas cannot be read, the rest is still shown with a warning. `cre registry list` now points to `cre quotas`.

### Patch Changes

- [#657](https://github.com/smartcontractkit/cre-cli/pull/657) [`b2e3b14`](https://github.com/smartcontractkit/cre-cli/commit/b2e3b144745eb32d0c8ef5b90fa67cbeea463713) Thanks [@akcll](https://github.com/akcll)! - Fix `workflow simulate --limits none` intermittently growing to several GB of memory and being OOM-killed. The simulator's workflow engine sized its user log channel buffer directly from the log event limit, so the effectively unbounded limit used by `--limits none` preallocated a ~16 GiB buffer per trigger subscription and per execution. Bump the embedded `chainlink` engine to a version that caps that buffer. The log event limit is still enforced per log line.

- [#654](https://github.com/smartcontractkit/cre-cli/pull/654) [`a9c952f`](https://github.com/smartcontractkit/cre-cli/commit/a9c952f4b1a73251866f9d9a4b116437292b4c4c) Thanks [@akcll](https://github.com/akcll)! - Update dependencies: bump `github.com/pion/dtls/v3` to v3.1.14 and pin `cross-spawn` to 7.1.2 in the release tooling.

- [#628](https://github.com/smartcontractkit/cre-cli/pull/628) [`85ddf4f`](https://github.com/smartcontractkit/cre-cli/commit/85ddf4fa22d8b8a9970d1cf31adb88440d9b4df9) Thanks [@anirudhwarrier](https://github.com/anirudhwarrier)! - Fix intermittent "unable to retrieve organization info" errors during credential validation. Non-2xx responses from the CRE API are now reported with their HTTP status instead of being decoded as empty organization data, transient failures (429, 5xx, connection resets, timeouts) are retried with jittered backoff, and the error now states which organization fields were missing.

- [#644](https://github.com/smartcontractkit/cre-cli/pull/644) [`c5f27e3`](https://github.com/smartcontractkit/cre-cli/commit/c5f27e362923f1fb2194d83aa759cfe6c3a82a51) Thanks [@timothyF95](https://github.com/timothyF95)! - Point the development and staging environments at the new Vault DON gateway hostname, `public-gateway.zone-a.stage.cre.chain.link`, replacing `cre-gateway-one-zone-a.main.stage.cldev.sh`, which is being deprecated.

- [#639](https://github.com/smartcontractkit/cre-cli/pull/639) [`ffe77b4`](https://github.com/smartcontractkit/cre-cli/commit/ffe77b43e892b3fa151b7ff7ef2effcd84195b62) Thanks [@timothyF95](https://github.com/timothyF95)! - Warn about private-key (EOA) ownership on every command that signs with `CRE_ETH_PRIVATE_KEY`, not just `workflow deploy`. `workflow pause`, `workflow activate`, `workflow delete`, `account link-key`, and `secrets create/update/delete/list` now print a warning that suggests multi-sig ownership with `--unsigned` or `--changeset`.

## 1.39.0

### Minor Changes

- [#566](https://github.com/smartcontractkit/cre-cli/pull/566) [`7276be0`](https://github.com/smartcontractkit/cre-cli/commit/7276be0eb801037fd04527c990f75f0e745c013d) Thanks [@russell-stern](https://github.com/russell-stern)! - Bump cre-sdk-go to v1.21.0 and @chainlink/cre-sdk to ^1.22.0

### Patch Changes

- [#620](https://github.com/smartcontractkit/cre-cli/pull/620) [`5a604f5`](https://github.com/smartcontractkit/cre-cli/commit/5a604f52c1d195d857bdc334aaa93ea165236e2a) Thanks [@timothyF95](https://github.com/timothyF95)! - Update staging url

- [#607](https://github.com/smartcontractkit/cre-cli/pull/607) [`29b8ebb`](https://github.com/smartcontractkit/cre-cli/commit/29b8ebb7b14c12486396fde646143cc62d97960c) Thanks [@ejacquier](https://github.com/ejacquier)! - Fix telemetry for commands that don't require login (`cre generate-bindings`, `cre workflow build`, `cre workflow hash`, etc.). Credentials are now attached silently when they exist on disk, so usage events from logged-in users are sent instead of being dropped. Commands remain fully usable while logged out.

- [#621](https://github.com/smartcontractkit/cre-cli/pull/621) [`5911eba`](https://github.com/smartcontractkit/cre-cli/commit/5911eba6d7b9c66bb5ae45dd83d50dd3bd8637ee) Thanks [@j-nowak](https://github.com/j-nowak)! - Build the CLI with Go 1.27.3, which distrusts the eight compromised eMudhra (emSign) intermediate CAs (CVE-2026-111943). Earlier builds accept TLS certificates issued from those keys, so an attacker on the network path could impersonate the CRE API, login, Vault gateway or RPC endpoints the CLI connects to. Release builds now take the Go version from `go.mod`.

- [#618](https://github.com/smartcontractkit/cre-cli/pull/618) [`831d425`](https://github.com/smartcontractkit/cre-cli/commit/831d42573aaf574ec06c55d28d4d73086e55f343) Thanks [@anirudhwarrier](https://github.com/anirudhwarrier)! - `cre secrets create`, `update`, `delete` and `list` now exit non-zero when the Vault rejects a request (for example "key does not exist" on update). Previously the failure was only printed and the command exited 0, so scripts and CI treated it as success.

## 1.38.0

Versions 1.9.0 to 1.38.0 were released from manually created tags, so they don't have changeset entries. See the [GitHub releases](https://github.com/smartcontractkit/cre-cli/releases) for their notes. This entry brings the changesets version back in line with the release tags.

## 1.8.2

### Patch Changes

- [#332](https://github.com/smartcontractkit/cre-cli/pull/332) [`31c1ab8`](https://github.com/smartcontractkit/cre-cli/commit/31c1ab8a500fa8ad1518ea610628302ba5ee76f2) Thanks [@timothyF95](https://github.com/timothyF95)! - Submit oauth secrets to vault DON

## 1.8.1

### Patch Changes

- [#333](https://github.com/smartcontractkit/cre-cli/pull/333) [`e6c2be1`](https://github.com/smartcontractkit/cre-cli/commit/e6c2be1c8ec1dfb635698b6731bbf11ca7c9ee67) Thanks [@timothyF95](https://github.com/timothyF95)! - Changeset test PR
