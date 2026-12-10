{{- define "structCodecField" -}}
['{{.Name}}', {{.CodecExpr}}]
{{- end -}}
// Code generated — DO NOT EDIT.
{{- if .CodecImports}}
import {
{{- range .CodecImports}}
  {{.}},
{{- end}}
} from '@solana/codecs'
{{- end}}
{{- if .UsesAddress}}
import { getAddressCodec, type Address } from '@solana/addresses'
{{- end}}
import {
{{- if .Events}}
  adaptTrigger,
  anchorCPILogTriggerConfig,
  bytesToBase64,
{{- end}}
  bytesToHex,
  calculateAccountsHash,
  encodeBorshVecU32,
  encodeForwarderReport,
  prepareSolanaReportRequest,
{{- if .UsesFloatSubkey}}
  prepareSubkeyFloatValue,
{{- end}}
{{- if .UsesSubkeyValue}}
  prepareSubkeyValue,
{{- end}}
  type Runtime,
  type SolanaAccountMeta,
  SolanaClient,
  solanaAccountMetasToJson,
  solanaAddressToBytes,
  type SolanaComputeConfig,
{{- if .Events}}
  type SolanaDecodedLog,
  type SolanaFilterLogTriggerRequestJson,
  type SolanaLog,
  type SolanaLogTriggerOptions,
  type SolanaSubkeyConfigJson,
  type SolanaValueComparatorJson,
  type Trigger,
{{- end}}
} from '@chainlink/cre-sdk'

export const {{.ProgramIDConst}} = '{{.ProgramID}}'

export const {{.IdlConst}} = {{.IdlJSON}} as const
{{- if .Events}}

// Base64 of the compact IDL JSON, passed to log triggers as contractIdlJson.
const {{.IdlB64Const}} = '{{.IdlB64}}'
{{- end}}
{{- if or .Accounts .Events}}

const DISCRIMINATOR_SIZE = 8

const expectDiscriminator = (label: string, expected: Uint8Array, data: Uint8Array): Uint8Array => {
  if (data.length < DISCRIMINATOR_SIZE) {
    throw new Error(`${label}: data too short for discriminator (${data.length} bytes)`)
  }
  for (let i = 0; i < DISCRIMINATOR_SIZE; i++) {
    if (data[i] !== expected[i]) {
      throw new Error(`${label}: discriminator mismatch`)
    }
  }
  return data.subarray(DISCRIMINATOR_SIZE)
}
{{- end}}
{{range .Types}}
{{- if .IsEnum}}
{{- if .IsDataEnum}}
export type {{.Name}} =
{{- range .Variants}}
  | { __kind: '{{.Name}}'{{range .Fields}}; {{.Name}}: {{.TSType}}{{end}} }
{{- end}}

export const {{.CodecConst}} = getDiscriminatedUnionCodec([
{{- range .Variants}}
  ['{{.Name}}', {{if .HasPayload}}getStructCodec([{{if .Fields}}
{{- range .Fields}}
    {{template "structCodecField" .}},
{{- end}}
  {{end}}]){{else}}getUnitCodec(){{end}}],
{{- end}}
])
{{- else}}
export enum {{.Name}} {
{{- range $i, $v := .Variants}}
  {{$v.Name}} = {{$i}},
{{- end}}
}

export const {{.CodecConst}} = getEnumCodec({{.Name}})
{{- end}}
{{- else}}
{{- if .Fields}}
export type {{.Name}} = {
{{- range .Fields}}
  {{.Name}}: {{.TSType}}
{{- end}}
}

export const {{.CodecConst}} = getStructCodec([
{{- range .Fields}}
  {{template "structCodecField" .}},
{{- end}}
])
{{- else}}
export type {{.Name}} = Record<string, never>

export const {{.CodecConst}} = getStructCodec([])
{{- end}}
{{- end}}
{{end}}
{{- range .Accounts}}
export const {{.ConstName}} = new Uint8Array([{{.Discriminator}}])

/**
 * Decodes raw {{.Name}} account data (with its 8-byte discriminator) into {{.TypeName}}.
 * Pure helper — there is no read capability; obtain the account bytes elsewhere.
 */
export const decode{{.Name}}Account = (data: Uint8Array): {{.TypeName}} =>
  {{.CodecConst}}.decode(expectDiscriminator('account {{.Name}}', {{.ConstName}}, data)) as {{.TypeName}}
{{end}}
{{- range .Events}}
export const {{.ConstName}} = new Uint8Array([{{.Discriminator}}])

/**
 * Decodes raw {{.Name}} event data (with its 8-byte discriminator) into {{.TypeName}}.
 */
export const decode{{.Name}}Event = (data: Uint8Array): {{.TypeName}} =>
  {{.CodecConst}}.decode(expectDiscriminator('event {{.Name}}', {{.ConstName}}, data)) as {{.TypeName}}
{{end}}
{{- if .Accounts}}
export const parseAnyAccount = (data: Uint8Array): {{range $i, $a := .Accounts}}{{if $i}} | {{end}}{{$a.TypeName}}{{end}} => {
  const disc = data.subarray(0, DISCRIMINATOR_SIZE)
  const matches = (expected: Uint8Array) => expected.every((b, i) => disc[i] === b)
{{- range .Accounts}}
  if (matches({{.ConstName}})) return decode{{.Name}}Account(data)
{{- end}}
  throw new Error(`unknown account discriminator: [${Array.from(disc).join(', ')}]`)
}
{{- end}}
{{- if .Events}}

export const parseAnyEvent = (data: Uint8Array): {{range $i, $e := .Events}}{{if $i}} | {{end}}{{$e.TypeName}}{{end}} => {
  const disc = data.subarray(0, DISCRIMINATOR_SIZE)
  const matches = (expected: Uint8Array) => expected.every((b, i) => disc[i] === b)
{{- range .Events}}
  if (matches({{.ConstName}})) return decode{{.Name}}Event(data)
{{- end}}
  throw new Error(`unknown event discriminator: [${Array.from(disc).join(', ')}]`)
}
{{- end}}
{{- range .Triggers}}

/**
 * Optional filter values for {{.Name}} log triggers. Set fields in one row to
 * AND those predicates. Multiple rows are OR alternatives, but current trigger
 * configuration supports only a single row. Leave unset for wildcard. Only top-level
 * scalar fields with supported subkey encodings are auto-filterable — nested
 * structs, vecs, arrays, bool, u128, and i128 need a manual SubkeyConfig.
 */
{{- if .FilterFields}}
export type {{.Name}}Filters = {
{{- range .FilterFields}}
  {{.Name}}?: {{.TSType}} | null
{{- end}}
}

export const encode{{.Name}}Subkeys = (filters: {{.Name}}Filters[]): SolanaSubkeyConfigJson[] => {
  if (filters.length > 1) {
    throw new Error('multiple filter rows are not supported for {{.Name}}; provide a single filter row')
  }
{{- range .FilterFields}}
  const {{.Name}}Comparers: SolanaValueComparatorJson[] = []
{{- end}}
  for (const f of filters) {
{{- range .FilterFields}}
    if (f.{{.Name}} != null) {
      {{.Name}}Comparers.push({
        operator: 'COMPARISON_OPERATOR_EQ',
        value: bytesToBase64({{.EncodeExpr}}),
      })
    }
{{- end}}
  }
  const subkeys: SolanaSubkeyConfigJson[] = []
{{- range .FilterFields}}
  if ({{.Name}}Comparers.length > 0) {
    subkeys.push({ path: ['{{.PathName}}'], comparers: {{.Name}}Comparers })
  }
{{- end}}
  return subkeys
}
{{- else}}
export type {{.Name}}Filters = Record<string, never>

export const encode{{.Name}}Subkeys = (filters: {{.Name}}Filters[]): SolanaSubkeyConfigJson[] => {
  if (filters.length > 1) {
    throw new Error('multiple filter rows are not supported for {{.Name}}; provide a single filter row')
  }
  return []
}
{{- end}}
{{- end}}
{{- if or .Accounts .Events}}
{{end}}
export class {{.ClassName}} {
  readonly programId: Uint8Array

  // The program ID is baked into the IDL, so it defaults to the generated
  // const — unlike EVM bindings where the address is a runtime value.
  constructor(
    private readonly client: SolanaClient,
    programId: string | Uint8Array = {{.ProgramIDConst}},
  ) {
    this.programId = typeof programId === 'string' ? solanaAddressToBytes(programId) : programId
  }

  /**
   * Publishes a pre-encoded Borsh payload through the CRE signer to this
   * program's on_report entrypoint via the keystone-forwarder.
   *
   * remainingAccounts must follow the keystone-forwarder account layout:
   *   - Index 0: forwarderState – the forwarder program's state account.
   *   - Index 1: forwarderAuthority – PDA derived from seeds
   *     ["forwarder", forwarderState, receiverProgram] under the forwarder program ID.
   *   - Index 2+: receiver-specific accounts required by the target program.
   *
   * The full account list is hashed (via calculateAccountsHash) into the report.
   * The on-chain forwarder strips indices 0 and 1 before CPI-ing into the
   * receiver, so they must be present and correctly ordered.
   */
  writeReport(
    runtime: Runtime<unknown>,
    payload: Uint8Array,
    remainingAccounts: SolanaAccountMeta[],
    computeConfig?: SolanaComputeConfig,
  ) {
    const report = runtime
      .report(
        prepareSolanaReportRequest(
          encodeForwarderReport({
            accountHash: calculateAccountsHash(remainingAccounts),
            payload,
          }),
        ),
      )
      .result()

    return this.client
      .writeReport(runtime, {
        remainingAccounts: solanaAccountMetasToJson(remainingAccounts),
        receiver: bytesToHex(this.programId),
        computeConfig,
        report,
      })
      .result()
  }

  /**
   * Publishes a Borsh Vec of pre-encoded element payloads (mirrors Go's
   * WriteReportFromBorshEncodedVec). Each element must already be fully
   * serialized for one Vec item on the wire.
   */
  writeReportFromBorshEncodedVec(
    runtime: Runtime<unknown>,
    elementPayloads: Uint8Array[],
    remainingAccounts: SolanaAccountMeta[],
    computeConfig?: SolanaComputeConfig,
  ) {
    return this.writeReport(runtime, encodeBorshVecU32(elementPayloads), remainingAccounts, computeConfig)
  }
{{- range .StructTypes}}

  writeReportFrom{{.Name}}(
    runtime: Runtime<unknown>,
    input: {{.Name}},
    remainingAccounts: SolanaAccountMeta[],
    computeConfig?: SolanaComputeConfig,
  ) {
    return this.writeReport(runtime, new Uint8Array({{.CodecConst}}.encode(input)), remainingAccounts, computeConfig)
  }

  writeReportFrom{{.Name}}s(
    runtime: Runtime<unknown>,
    inputs: {{.Name}}[],
    remainingAccounts: SolanaAccountMeta[],
    computeConfig?: SolanaComputeConfig,
  ) {
    return this.writeReportFromBorshEncodedVec(
      runtime,
      inputs.map((input) => new Uint8Array({{.CodecConst}}.encode(input))),
      remainingAccounts,
      computeConfig,
    )
  }
{{- end}}
{{- range .Triggers}}

  /**
   * Registers a typed log trigger for {{.Name}} events. The trigger
   * output is adapted to the decoded {{.Name}} data alongside the raw log.
   * Pass opts.cpi for events emitted via Anchor's emit_cpi!.
   */
  logTrigger{{.Name}}Log(
    filterName: string,
    filters: {{.Name}}Filters[] = [],
    opts?: SolanaLogTriggerOptions,
  ): Trigger<SolanaLog, SolanaDecodedLog<{{.TypeName}}>> {
    const config: SolanaFilterLogTriggerRequestJson = {
      name: filterName,
      address: bytesToBase64(this.programId),
      eventName: '{{.EventName}}',
      contractIdlJson: {{$.IdlB64Const}},
      subkeys: encode{{.Name}}Subkeys(filters),
    }
    if (opts?.cpi) {
      config.cpiFilterConfig = anchorCPILogTriggerConfig(this.programId)
    }
    return adaptTrigger(this.client.logTrigger(config), (log) => ({
      log,
      data: decode{{.Name}}Event(log.data),
    }))
  }
{{- end}}
}
