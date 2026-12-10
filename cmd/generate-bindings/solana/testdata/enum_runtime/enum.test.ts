import { strict as assert } from 'node:assert'
import { answerCodec, questionCodec, decodeQuestionAccount, type Answer } from './EnumFixture'

const cases: [Answer, number[]][] = [
  [{ __kind: 'Outcome', fields: [42, { value: 7 }] }, [0, 42, 7]],
  [{ __kind: 'Void' }, [1]],
  [{ __kind: 'Named', amount: 0x1234, detail: { value: 9 } }, [2, 0x34, 0x12, 9]],
]
for (const [value, bytes] of cases) {
  assert.deepEqual(Array.from(answerCodec.encode(value)), bytes)
  assert.deepEqual(answerCodec.decode(new Uint8Array(bytes)), value)
}
const question = { answer: cases[0][0] }
assert.deepEqual(Array.from(questionCodec.encode(question)), [1, 0, 42, 7])
assert.deepEqual(decodeQuestionAccount(new Uint8Array([1, 2, 3, 4, 5, 6, 7, 8, 1, 0, 42, 7])), question)
assert.deepEqual(Array.from(questionCodec.encode({ answer: null })), [0])
