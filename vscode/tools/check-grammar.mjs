// check-grammar.mjs checks that three lists agree: the compiler lexer, this TextMate grammar, and the
// reserved-name section of `site/reference/034_syntax.md`.
// The approach matches the highlighter check in site/tools-site/check-site.mjs: real `nf tokens`
// output is the reference. First, the grammar's name list (keywords and reserved names) must match
// the site list verbatim in both directions, and the three numbers in that sentence (keywords,
// built-in names, total) are checked too. Second, every operator in the grammar is sent through
// `nf tokens`; unrecognized or differently spelled ones fail on the spot. Third, longer operators
// come first: TextMate takes the first matching branch, so putting short ones first splits `<=` into `<` plus `=`.
// Run: node tools/check-grammar.mjs (or npm run check)
import { execFileSync } from 'node:child_process'
import { existsSync, mkdtempSync, readFileSync, readdirSync, rmSync, statSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { dirname, join, resolve } from 'node:path'
import { fileURLToPath } from 'node:url'

const here = dirname(fileURLToPath(import.meta.url))
const extRoot = resolve(here, '..')
const repoRoot = resolve(extRoot, '..')
// Always check against a compiler built from current sources: the bundled root
// nf.exe is a release artifact and lags behind language changes. NF_EXE overrides it.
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
  const buildDir = mkdtempSync(join(tmpdir(), 'nf-grammar-build-'))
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

const fail = []
const bad = (msg) => fail.push(msg)

// Collect the branches of every (?<![\w$])(a|b|c)(?![\w$]) shape in the grammar that are plain identifiers.
function namesFromGrammar(grammar) {
  const out = new Set()
  const walk = (node) => {
    if (Array.isArray(node)) {
      node.forEach(walk)
      return
    }
    if (node && typeof node === 'object') {
      if (typeof node.match === 'string') {
        for (const m of node.match.matchAll(/\(([^()]*)\)/g)) {
          const parts = m[1].split('|')
          if (parts.every((p) => /^[A-Za-z_][A-Za-z0-9_]*$/.test(p))) {
            parts.forEach((p) => out.add(p))
          }
        }
      }
      Object.values(node).forEach(walk)
    }
  }
  walk(grammar.repository)
  return out
}

// Both the operator and punctuation lists are extracted: the Nef lexer classifies parentheses,
// colons, commas, and similar as op tokens, while the grammar scopes them as punctuation.*, so each
// Each operator field branch is split: `\|` is the operator's own vertical bar, and only an unescaped bar is a separator.
function opsFromGrammar(grammar) {
  // Split one alternation into spellings: `\|` is the operator's own bar, and an unescaped bar is a separator.
  const splitAlternation = (raw) => {
    const body = raw.replace(/^\(/, '').replace(/\)$/, '')
    const parts = []
    let cur = ''
    for (let i = 0; i < body.length; i++) {
      if (body[i] === '\\') {
        cur += body[i] + body[i + 1]
        i++
        continue
      }
      if (body[i] === '|') {
        parts.push(cur)
        cur = ''
        continue
      }
      cur += body[i]
    }
    parts.push(cur)
    return parts.map((p) => p.replace(/\\(.)/g, '$1'))
  }
  const out = []
  // The operator entry is a whole alternation; the ten punctuation entries each have one token.
  for (const rule of grammar.repository.operators.patterns) out.push(...splitAlternation(rule.match))
  for (const rule of grammar.repository.punctuation.patterns) out.push(rule.match.replace(/\\(.)/g, '$1'))
  return out
}

// The "reserved names" section of `site/reference/034_syntax.md` is the user-facing source of this list.
function namesFromSite() {
  const page = readFileSync(join(repoRoot, 'site', 'reference', '034_syntax.md'), 'utf8')
  const section = page.split(/^## /m).find((s) => s.startsWith('保留标识符'))
  if (!section) {
    bad('站上 034_syntax.md 里没有"保留标识符"那一节，这张对照没法做')
    return null
  }
  const rows = [...section.matchAll(/^\| (.+?) \| (.+)\|$/gm)]
  const kwRow = rows.find((r) => r[1].trim() === '关键字')
  const counts = section.match(/(\d+) 个关键字，加上 (\d+) 个内建名称，一共 (\d+) 个词/) ??
    section.match(/共有 (\d+) 个关键字和 (\d+) 个内建标识符（合计 (\d+) 个）/)
  if (!kwRow || !counts) {
    bad(`站上 034_syntax.md 那一节读不出关键字那一行或那三个数（行 ${Boolean(kwRow)}、数 ${Boolean(counts)}），这张对照没法做`)
    return null
  }
  const words = (cell) => [...cell.matchAll(/`([^`]+)`/g)].flatMap((m) => m[1].trim().split(/\s+/))
  const keywords = new Set(words(kwRow[2]))
  const reserved = new Set()
  for (const r of rows) {
    if (r === kwRow || r[1].trim() === '类别') continue
    for (const w of words(r[2])) {
      if (!keywords.has(w)) reserved.add(w)
    }
  }
  return { keywords, reserved, listed: Number(counts[1]), reservedCount: Number(counts[2]), total: Number(counts[3]) }
}

// Run nf tokens on a probe file to split it into tokens, keeping only name and op kinds.
function lexedAs(file) {
  const raw = execFileSync(nfExe, ['tokens', file], { encoding: 'utf8' }).replace(/\r/g, '')
  const names = new Set()
  const ops = new Set()
  for (const line of raw.split('\n')) {
    const m = /^(name|op):(.*)$/.exec(line)
    if (!m) continue
    ;(m[1] === 'name' ? names : ops).add(m[2])
  }
  return { names, ops }
}

const grammar = JSON.parse(readFileSync(join(extRoot, 'syntaxes', 'nf.tmLanguage.json'), 'utf8'))
const gNames = namesFromGrammar(grammar)
const gOps = opsFromGrammar(grammar)

const fromSite = namesFromSite()
if (fromSite) {
  const expected = new Set([...fromSite.keywords, ...fromSite.reserved])
  const missing = [...expected].filter((w) => !gNames.has(w))
  const extra = [...gNames].filter((w) => !expected.has(w))
  if (missing.length) bad(`语法文件漏了这些名字：${missing.join(' ')}`)
  if (extra.length) bad(`语法文件里多出不认识的名字：${extra.join(' ')}`)
  if (fromSite.keywords.size !== fromSite.listed) {
    bad(`站上那一节写关键字 ${fromSite.listed} 个，格子里实际列了 ${fromSite.keywords.size} 个`)
  }
  if (fromSite.reserved.size !== fromSite.reservedCount) {
    bad(`站上那一节写内建名称 ${fromSite.reservedCount} 个，格子里实际列了 ${fromSite.reserved.size} 个`)
  }
  if (expected.size !== fromSite.total) {
    bad(`站上那一节写合计 ${fromSite.total}，两张名单并起来是 ${expected.size} 个`)
  }
}

for (let i = 1; i < gOps.length; i++) {
  if (gOps[i].length > gOps[i - 1].length) {
    bad(`运算符表第 ${i + 1} 个 ${gOps[i]} 比前一个 ${gOps[i - 1]} 长：长的必须排前面`)
    break
  }
}

const tmp = mkdtempSync(join(tmpdir(), 'nf-grammar-'))
try {
  const probe = join(tmp, 'probe.nf')
  writeFileSync(probe, [...gNames].join(' ') + '\n' + gOps.join(' ') + '\n')
  const real = lexedAs(probe)
  const notName = [...gNames].filter((w) => !real.names.has(w))
  const notOp = gOps.filter((o) => !real.ops.has(o))
  if (notName.length) bad(`这些名字在 nf 的词法层里不是记号：${notName.join(' ')}`)
  if (notOp.length) bad(`这些运算符 nf 词法层认不出，或写法不同：${notOp.join(' ')}`)
  const strayOps = [...real.ops].filter((o) => !gOps.includes(o))
  if (strayOps.length) bad(`nf 把这些也当运算符，语法文件里没有：${strayOps.join(' ')}`)
} finally {
  rmSync(tmp, { recursive: true, force: true })
}

if (fail.length) {
  console.error(`nf 语法表对账不通过（${fail.length} 条）：`)
  for (const f of fail) console.error('  ' + f)
  process.exit(1)
}
console.log(`nf 语法表对账通过：名字 ${gNames.size} 个、运算符 ${gOps.length} 个，与 nf tokens 同一套`)
