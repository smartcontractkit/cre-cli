import { spawnSync } from 'node:child_process'
import { copyFileSync, mkdtempSync, rmSync } from 'node:fs'
import { join } from 'node:path'

const fixture = import.meta.dir
const output = mkdtempSync(join(fixture, '.enum-runtime-'))

const run = (command: string, args: string[]) => {
  const result = spawnSync(command, args, { cwd: fixture, stdio: 'inherit' })
  if (result.error) throw result.error
  if (result.status !== 0) throw new Error(`${command} exited with status ${result.status}`)
}

try {
  run('go', ['run', 'generate.go', 'enum_fixture.json', output])
  copyFileSync(join(fixture, 'enum.test.ts'), join(output, 'enum.test.ts'))
  run(process.execPath, [
    join(fixture, 'node_modules/typescript/bin/tsc'),
    '--noEmit', '--skipLibCheck', '--target', 'ES2022', '--module', 'ESNext',
    '--moduleResolution', 'Bundler', '--typeRoots', join(fixture, 'node_modules/@types'),
    join(output, 'EnumFixture.ts'), join(output, 'enum.test.ts'),
  ])
  run(process.execPath, ['run', join(output, 'enum.test.ts')])
} finally {
  rmSync(output, { recursive: true, force: true })
}
