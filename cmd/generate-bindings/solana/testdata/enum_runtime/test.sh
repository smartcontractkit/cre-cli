#!/usr/bin/env bash
set -euo pipefail

root=$(git rev-parse --show-toplevel)
fixture="$root/cmd/generate-bindings/solana/testdata/enum_runtime"
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

printf '{"private":true,"type":"module"}\n' > "$tmp/package.json"
npm install --prefix "$tmp" --no-audit --no-fund \
  @chainlink/cre-sdk@1.24.0 @solana/codecs@6.10.0 @solana/addresses@6.10.0 \
  typescript@5.9.3 tsx@4.23.15 @types/node@26.6.11
cd "$root"
go run "$fixture/generate.go" "$fixture/enum_fixture.json" "$tmp"
cp "$fixture/enum.test.ts" "$tmp/enum.test.ts"
"$tmp/node_modules/.bin/tsc" --noEmit --skipLibCheck --target ES2022 \
  --module ESNext --moduleResolution Bundler --typeRoots "$tmp/node_modules/@types" \
  "$tmp/EnumFixture.ts" "$tmp/enum.test.ts"
cd "$tmp"
node --import tsx enum.test.ts
