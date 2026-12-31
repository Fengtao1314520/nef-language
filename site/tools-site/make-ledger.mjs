// Generate `核对清单.json`: every "code + claimed output" pair on the site is actually run once.
//
// Whether code is valid is checked by tools-site/check-site.mjs; this file checks the other end - **whether the claimed output is real**.
// It runs a compiler built from current sources via `nf file.nf` (compile in memory and execute
// straight away), so it verifies examples and, in passing, that direct execution and built executables use the same back end.
//
// How fenced blocks are split into "a standalone example" and "a piece of a project" lives in
// example-groups.mjs, shared with check-site.mjs - the same cross-file example must mean the same thing in both.
//
// Run: npm run ledger (builds current sources automatically; NF_EXE overrides the compiler)

import { existsSync, mkdirSync, mkdtempSync, readFileSync, readdirSync, rmSync, statSync, writeFileSync } from 'node:fs'
import { dirname, join, relative, resolve } from 'node:path'
import { fileURLToPath } from 'node:url'
import { execFileSync } from 'node:child_process'
import { tmpdir } from 'node:os'

import { blocks, groupsOf, isEntry, walk } from './example-groups.mjs'

const here = dirname(fileURLToPath(import.meta.url))
const siteRoot = resolve(here, '..')
const repoRoot = resolve(siteRoot, '..')
const defaultNfExe = join(repoRoot, process.platform === 'win32' ? 'nf.exe' : 'nf')
function resolveNfExe() {
  if (process.env.NF_EXE) return process.env.NF_EXE
  const compilerDir = join(repoRoot, 'compiler')
  let newestSrc = 0
  const walkGo = (dir) => {
    for (const e of readdirSync(dir, { withFileTypes: true })) {
      const p = join(dir, e.name)
      if (e.isDirectory()) walkGo(p)
      else if (e.name.endsWith('.go')) newestSrc = Math.max(newestSrc, statSync(p).mtimeMs)
    }
  }
  walkGo(compilerDir)
  if (existsSync(defaultNfExe) && statSync(defaultNfExe).mtimeMs >= newestSrc) return defaultNfExe
  const buildDir = mkdtempSync(join(tmpdir(), 'nf-ledger-build-'))
  const built = join(buildDir, process.platform === 'win32' ? 'nf.exe' : 'nf')
  try {
    execFileSync('go', ['build', '-o', built, './cmd/nf'], { cwd: compilerDir, stdio: 'pipe' })
  } catch (err) {
    rmSync(buildDir, { recursive: true, force: true })
    throw new Error(`cannot build current nf compiler: ${err.message}`)
  }
  process.on('exit', () => rmSync(buildDir, { recursive: true, force: true }))
  return built
}
const nfExe = resolveNfExe()

// An output block counts as this example's output only when it **immediately follows** the code block.
// A paragraph in between excludes it - otherwise text saying "the next section is about something else"
// would be paired here and the ledger would gain a phantom "mismatch".
function claimedBlock(list, i) {
  const next = list[i + 1]
  if (!next || next.lang !== 'text') return ''
  if (next.line !== list[i].end + 2) return ''
  return next.body
}

// A single-value output is written inline: `console.print(x)   // 3`
function inlineClaims(code) {
  return code
    .split('\n')
    .map((l) => {
      const m = /console\.print\(.*\)\s*\/\/\s*(.+)$/.exec(l)
      return m ? m[1].trim() : ''
    })
    .filter((s) => s.length > 0)
}

// Run for real (a project is several .nf files in one temporary directory). Besides "match / mismatch",
// several kinds of unrunnable cases are recorded separately: syntax the compiler has not implemented,
// a case needing external input (reading a file or waiting for keyboard input), and a genuinely
// different result. Mixing them would treat "not done in this version" as "the site is wrong".
function runFiles(dir, entryName, needArgs, needStdin) {
  const argv = [join(dir, entryName)]
  if (needArgs) argv.push('甲', '乙')
  const opts = { cwd: dir, encoding: 'utf8', timeout: 60000 }
  if (needStdin) opts.input = '第一行\n第二行\n'
  try {
    const out = execFileSync(nfExe, argv, opts)
    return { ok: true, out }
  } catch (e) {
    const out = (e.stdout || '') + (e.stderr || '')
    return { ok: false, out, code: e.status }
  }
}

const todo = [
  '后端还没做到这些',
  '还没接到后端',
  '还不支持',
  '还没做',
  '读不到文件',
]

const rows = []
let ran = 0
let bad = 0
const workDir = join(tmpdir(), `nef-ledger-${process.pid}`)
rmSync(workDir, { recursive: true, force: true })
mkdirSync(workDir, { recursive: true })

// verdict compares the actual output with the claim and returns the ledger line; only a mismatch is bad.
function verdict(r, claim) {
  const why = todo.find((w) => r.out.includes(w))
  if (!r.ok && why) return `等后端或等现场（${why}）`
  if (!r.ok) {
    bad++
    return `跑不起来（退出码 ${r.code}）：${r.out.trim().slice(0, 120)}`
  }
  if (r.out.trimEnd() !== claim.trimEnd()) {
    bad++
    return `对不上：实得 ${JSON.stringify(r.out.trimEnd()).slice(0, 200)}`
  }
  return '真跑过，输出一致'
}

try {
  let caseNo = 0
  for (const f of walk(siteRoot)) {
    const md = readFileSync(f, 'utf8')
    const list = blocks(md)
    const page = relative(siteRoot, f).replace(/\\/g, '/')

    for (const g of groupsOf(md)) {
      if (g.bad) continue // an nf-bad block checks the exact error message and belongs to check-site.mjs
      // A borrowed piece is only "needed for the run", not an extra example on the site;
      // a `json:` piece is a package manifest (nf.json), not Nef code, so it is neither in the ledger nor a candidate for entry file.
      const own = g.items.filter((it) => !it.borrowed && !it.data)
      if (!own.length) continue // only a manifest, with no code to run
      const last = own.length - 1
      const project = own.length > 1
      const entry = own[last]
      // A project's claimed output is the block right after its entry file; inline comments all count
      const block = claimedBlock(list, list.findIndex((b) => b.line === entry.line))
      const inline = inlineClaims(own.map((it) => it.body).join('\n'))
      const claim = block || (inline.length ? inline.join('\n') : '')

      let state = '这一段没声称输出'
      if (claim) {
        const dir = join(workDir, `case${++caseNo}`)
        mkdirSync(dir, { recursive: true })
        const ownIdx = own.map((it) => g.items.indexOf(it))
        const names = g.items.map((it, i) => it.name ?? `part${i}.nf`)
        names.forEach((nm, i) => {
          const to = join(dir, nm)
          mkdirSync(join(to, '..'), { recursive: true }) // a package example lives under `libs/<name>/`
          writeFileSync(to, g.items[i].body)
        })
        const ownEntry = names[ownIdx[last]]
        // The entry file of a project sits at its root and is not imported by any other source file
        // (`libs/` pieces are the imported side; running them alone only yields "cannot resolve imported libs/x")
        const entryName = project ? names.find((nm) => !nm.includes('/') && isEntry(dir, nm)) ?? ownEntry : ownEntry
        const whole = own.map((it) => it.body).join('\n')
        // Two cases need external input: reading args or waiting for keyboard input
        const r = runFiles(dir, entryName, /\bargs\b/.test(whole), /console\.read\(/.test(whole))
        ran++
        state = verdict(r, claim)
      }

      own.forEach((it, i) => {
        const tail = i === last
        rows.push({
          页面: page,
          代码行: it.line,
          代码: it.body,
          声称输出: tail ? claim : '',
          写法: tail && block ? '输出块' : tail && inline.length ? '行内注释' : '无',
          检查器: '已过 nf check',
          输出状态: tail ? state : '工程的一片，跟着主文件一起跑'
        })
      })
    }
  }
} finally {
  rmSync(workDir, { recursive: true, force: true })
}

const out = {
  说明: '站上所有例子的台账。代码那一列由 tools-site/check-site.mjs 与编译器逐条核对；' +
    '输出那一列用当前源码构建的 nf.exe（`nf 文件.nf`：内存里编译完直接执行）真跑一遍，' +
    '与声称的输出一字一样才算过。连着排的几个具名块算一个工程，落到同一个目录里跑主文件。',
  共: rows.length,
  有输出的条数: rows.filter((r) => r.声称输出).length,
  真跑过的条数: ran,
  对不上的条数: bad,
  用输出块的: rows.filter((r) => r.写法 === '输出块').length,
  用行内注释的: rows.filter((r) => r.写法 === '行内注释').length,
  条目: rows
}

const target = join(siteRoot, '核对清单.json')
mkdirSync(dirname(target), { recursive: true })
writeFileSync(target, JSON.stringify(out, null, 2) + '\n')
console.log(
  `记了 ${out.共} 段例子，其中 ${out.有输出的条数} 段声称了输出；真跑了 ${ran} 段，对不上 ${bad} 段。` +
    (bad ? '' : '（全部一致）')
)
if (bad) {
  for (const r of out.条目.filter((x) => x.输出状态 !== '真跑过，输出一致' && x.声称输出)) {
    console.log(`  ${r.页面}:${r.代码行} —— ${r.输出状态}`)
  }
  process.exitCode = 1
}
