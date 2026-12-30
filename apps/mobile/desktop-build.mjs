import { build } from 'esbuild'
import { mkdirSync, copyFileSync, existsSync } from 'node:fs'
import { fileURLToPath } from 'node:url'

process.chdir(fileURLToPath(new URL('.', import.meta.url)))
const out = 'dist/desktop'
mkdirSync(out, { recursive: true })
const runtime = process.platform === 'win32' ? 'node.exe' : 'node'
copyFileSync(process.execPath, out + '/' + runtime)
await build({
  absWorkingDir: process.cwd(),
  entryPoints: ['server/desktop.mjs'],
  platform: 'node',
  target: 'node22',
  bundle: true,
  format: 'esm',
  banner: {
    js: "import { createRequire as workyRequire } from 'node:module';const require = workyRequire(import.meta.url);",
  },
  external: existsSync('node_modules/@anthropic-ai/claude-agent-sdk')
    ? []
    : ['@anthropic-ai/claude-agent-sdk'],
  outfile: out + '/bridge.mjs',
})
