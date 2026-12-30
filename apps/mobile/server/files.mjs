import { execFile } from 'node:child_process'
import { promisify } from 'node:util'
import path from 'node:path'
import { lstat, realpath, readFile, readdir } from 'node:fs/promises'

const run = promisify(execFile)
export async function git(cwd, ...args) {
  return (
    await run('git', ['--no-optional-locks', '--literal-pathspecs', '-c', 'core.quotePath=false', ...args], {
      cwd,
      windowsHide: true,
      maxBuffer: 4 * 1024 * 1024,
      timeout: 12000,
    })
  ).stdout
}
export async function worktrees(roots) {
  const projects = new Map()
  const names = new Set()
  const duplicates = new Set()
  for (const root of new Set(roots)) {
    const name = path.basename(root)
    if (names.has(name)) duplicates.add(name)
    names.add(name)
  }
  for (const root of roots) {
    const list = await git(root, 'worktree', 'list', '--porcelain', '-z')
    for (const record of list.split('\0\0')) {
      if (!record.startsWith('worktree ')) continue
      const [line, ...props] = record.split('\0')
      if (props.includes('bare')) continue
      const cwd = await realpath(line.slice(9)).catch(() => null)
      if (!cwd) continue
      const branch = props.find((x) => x.startsWith('branch '))?.slice(18) || 'HEAD'
      const name = path.basename(root)
      projects.set(cwd, { cwd, project: duplicates.has(name) ? root : name, branch })
    }
  }
  return [...projects.values()]
}
export function relative(name) {
  if (
    typeof name !== 'string' ||
    name.includes('\0') ||
    name.includes('\\') ||
    name.includes(':') ||
    name.split('/').some((n) => !n || n === '.' || n === '..' || n.toLowerCase() === '.git')
  )
    throw Error('잘못된 경로')
  return name
}
export async function browse(cwd, name) {
  let target = cwd
  for (const part of name ? relative(name).split('/') : []) {
    target = path.join(target, part)
    if ((await lstat(target)).isSymbolicLink()) throw Error('링크를 열 수 없습니다.')
  }
  const rel = path.relative(cwd, await realpath(target))
  if (rel === '..' || rel.startsWith('..' + path.sep) || path.isAbsolute(rel)) throw Error('작업 폴더 밖입니다.')
  const info = await lstat(target)
  if (info.isDirectory()) {
    const entries = (await readdir(target, { withFileTypes: true }))
      .filter((x) => x.name.toLowerCase() !== '.git' && (x.isDirectory() || x.isFile()))
      .map((x) => ({ name: x.name, dir: x.isDirectory() }))
      .sort((a, b) => Number(b.dir) - Number(a.dir) || a.name.localeCompare(b.name))
    return { entries: entries.slice(0, 3000), truncated: entries.length > 3000 }
  }
  if (!info.isFile() || info.size > 512 * 1024) throw Error('512 KB 이하의 텍스트 파일만 열 수 있습니다.')
  const data = await readFile(target)
  if (data.includes(0)) throw Error('바이너리 파일입니다.')
  return { text: data.toString('utf8') }
}
const flags = ['--no-ext-diff', '--no-textconv', '--no-renames', '--no-color']
function stat(line) {
  const [a, d, ...parts] = line.replace(/\0$/, '').split('\t')
  return { name: parts.join('\t'), add: +a || 0, del: +d || 0, binary: a === '-' }
}
export async function changes(cwd) {
  const base = await git(cwd, 'rev-parse', '--verify', 'HEAD')
    .then((x) => x.trim())
    .catch(() => null)
  const [out, listed] = await Promise.all([
    base ? git(cwd, 'diff', ...flags, '--numstat', '-z', base) : git(cwd, 'ls-files', '--deleted', '-z'),
    git(cwd, 'ls-files', '--others', ...(!base ? ['--cached'] : []), '--exclude-standard', '-z'),
  ])
  const files = new Map()
  const deleted = new Set()
  for (const line of out.split('\0').filter(Boolean)) {
    if (!base) deleted.add(line)
    else {
      const file = stat(line)
      files.set(file.name, file)
    }
  }
  for (const name of new Set(listed.split('\0'))) {
    if (!name || name.endsWith('/') || deleted.has(name)) continue
    if (base && files.has(name)) {
      // A staged removal plus an untracked replacement refers to one disk file.
      const result = await git(cwd, 'diff', ...flags, '--numstat', '-z', base + ':' + name, '--', name)
      if (result) files.set(name, { ...stat(result), name, replaced: true })
      else files.delete(name)
    } else files.set(name, { name, add: 0, del: 0, new: true })
  }
  return { base, files: [...files.values()] }
}
export async function diff(cwd, name) {
  const { base, files } = await changes(cwd)
  const file = files.find((x) => x.name === relative(name))
  if (!file || file.binary) throw Error('비교할 수 없는 파일입니다. 새로고침해 주세요.')
  if (file.new || !base) {
    const { text } = await browse(cwd, name)
    if (text === undefined) throw Error('폴더는 비교할 수 없습니다.')
    if (!text) return { text: '', base }
    const lines = text.replace(/\r\n/g, '\n').replace(/\n$/, '').split('\n')
    return { text: '@@ -0,0 +1,' + lines.length + ' @@\n+' + lines.join('\n+'), base }
  }
  return {
    text: await git(cwd, '-c', 'diff.suppressBlankEmpty=false', 'diff', ...flags,
      file.replaced ? base + ':' + name : base, '--', name),
    base,
  }
}
