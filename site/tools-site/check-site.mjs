// The site's five hard checks:
//   1. The highlighter and the compiler must agree on one token set;
//   2. Every ```nf block on the site must pass the compiler check;
//   3. Every ```nf-bad block (an example of invalid code) must be rejected with the exact expected message;
//   4. Every link in config must point to a real page;
//   5. Hard-coded numbers on the site (keywords, Facts fields, group.action names) must match the source,
//      and the retired term ("read-only reference") must never reappear.
//
// Run: node tools-site/check-site.mjs   (or npm run check)

import { execFileSync } from 'node:child_process'
import { existsSync, mkdirSync, mkdtempSync, readFileSync, readdirSync, rmSync, statSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { dirname, join, relative, resolve } from 'node:path'
import { fileURLToPath } from 'node:url'

import { tokenize } from '../.vitepress/theme/nef-highlight.mjs'
// Fenced blocks are split into a "standalone example" versus "a multi-file project" by one rule set (example-groups.mjs):
// the ledger runs its output from the same rule, and this checker feeds it the same way; duplicating the rule would drift.
import { blocks, groupsOf, isEntry, walk } from './example-groups.mjs'

const here = dirname(fileURLToPath(import.meta.url))
const siteRoot = resolve(here, '..')
const repoRoot = resolve(siteRoot, '..')
// Always check the site against a compiler built from current sources: the bundled
// root nf.exe is a release artifact and lags behind language/runtime changes.
// NF_EXE can override the binary explicitly.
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
  const buildDir = mkdtempSync(join(tmpdir(), 'nf-site-'))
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

// ---------- 1. Do the highlighter and compiler share one token set? ----------

// Comparison rule for nf.exe tokens: keywords and reserved names both map to name; comments are excluded;
// strings and characters compare by type only—the compiler returns decoded text while the highlighter sees the source form.
function jsTokens(src) {
  const out = []
  for (const t of tokenize(src)) {
    switch (t.kind) {
      case 'nl': out.push('nl:\\n'); break
      case 'comment': case 'plain': break
      case 'keyword': case 'reserved': out.push('name:' + t.text); break
      case 'str': case 'interp': case 'char': out.push(t.kind); break
      default: out.push(`${t.kind}:${t.text}`)
    }
  }
  return out
}

// nf tokens emit one `kind:text` per line. Decoded string contents may contain real newlines;
// those continuation lines have no type prefix and are dropped—strings are compared by type only anyway.
function goTokens(file) {
  const raw = execFileSync(nfExe, ['tokens', file], { encoding: 'utf8' }).replace(/\r/g, '')
  const out = []
  for (const line of raw.split('\n')) {
    if (line.length === 0) continue
    const m = /^(nl|name|num|str|interp|char|op):/.exec(line)
    if (!m) continue
    const kind = m[1]
    out.push(kind === 'str' || kind === 'interp' || kind === 'char' ? kind : line)
  }
  return out
}

function checkHighlight(files, tmp) {
  let checked = 0
  const bad = []
  for (const f of files) {
    for (const b of blocks(readFileSync(f, 'utf8'))) {
      if (!/^(nf|nf-frag|nf-bad)$/.test(b.lang)) continue
      checked++
      const probe = join(tmp, `probe-${checked}.nf`)
      writeFileSync(probe, b.body)
      const js = jsTokens(b.body)
      let go
      try {
        go = goTokens(probe)
      } catch {
        continue // Fragments that do not even lex are reported by the second check; skip them here.
      }
      if (js.join('|') !== go.join('|')) {
        bad.push({ file: relative(siteRoot, f), line: b.line, js: js.join(' '), go: go.join(' ') })
      }
    }
  }
  return { checked, bad }
}

// ---------- 2. Examples: ```nf must pass the check, ```nf-bad must be rejected ----------

// A `// 报：xxx` note in a block is the error the author saw; the compiler must reproduce it verbatim.
function expectedMsgs(group) {
  const out = []
  for (const it of group.items) {
    for (const m of it.body.matchAll(/\/\/\s*报：(.+)/g)) out.push(m[1].trim())
  }
  return out
}

function checkExamples(files, tmp) {
  const bad = []
  let n = 0
  for (const f of files) {
    for (const g of groupsOf(readFileSync(f, 'utf8'))) {
      n++
      const dir = join(tmp, `case-${n}`)
      mkdirSync(dir, { recursive: true })
      const sources = g.items.map((it, i) => ({
        name: it.name ?? `part${i}.nf`,
        body: it.body,
        line: it.line
      }))
      for (const s of sources) {
        const to = join(dir, s.name)
        mkdirSync(join(to, '..'), { recursive: true }) // Project examples with packages place files under `libs/<package>/`.
        writeFileSync(to, s.body)
      }
      const run = (s) => {
        try {
          execFileSync(nfExe, ['check', join(dir, s.name)], { encoding: 'utf8', stdio: ['ignore', 'pipe', 'pipe'] })
          return { out: '', failed: false }
        } catch (e) {
          return { out: ((e.stdout ?? '') + (e.stderr ?? '')).trim(), failed: true }
        }
      }
      // Only the piece at the project root is the entry point: the command line takes a single entry file, and pieces under `libs/`
      // are referenced code; running them alone only produces "this import of libs/x is not recognized".
      const entries = sources.filter((s) => !s.name.includes('/') && isEntry(dir, s.name))
      const run1 = entries.map(run)
      if (g.bad) {
        const wanted = expectedMsgs(g)
        const got = run1
        const text = got.map((r) => r.out).join('\n')
        if (!got.some((r) => r.failed)) {
          bad.push({ file: relative(siteRoot, f), line: sources[0].line, out: '标了 nf-bad 的这段，编译器居然没拦' })
          continue
        }
        // The site's `// 报：…` line must equal the compiler line as a whole (ignoring the leading "filename line N column M:").
        // Comparing only "the output contains this substring" would miss a changed tail—readers copy the whole line from the site.
        // Messages sometimes contain this checker's temporary directory (the mutual-import case prints the full path); strip it because readers never see it.
        const flat = dir.replaceAll('\\', '/')
        const said = text.split(/\r?\n/).map((l) => l
          .replaceAll('\\', '/')
          .replaceAll(flat + '/', '')
          .replace(/^.*? 第 \d+ 行第 \d+ 列：/, '')
          // Standard English diagnostics: file:line:col: error: message. Same rule as the Chinese prefix above:
          // strip the location and severity only, then require the whole remaining message to match exactly.
          .replace(/^.*?:\d+:\d+: error: /, '')
          // Load-stage errors (opening the container, finding the package root) carry only a file name, not a line and column: that prefix is also a location,
          // so the site's `// 报：` must not include `main.nf:`—readers see that same prefix in their own projects.
          .replace(/^.*?\.(nf|json)：/, '')
          .replace(/^.*?\.(nf|json): /, '')
          .trim())
        for (const w of wanted) {
          if (!said.includes(w)) {
            bad.push({ file: relative(siteRoot, f), line: sources[0].line, out: `说好的报错「${w}」不是编译器那句完整的话，实际是：\n${text}` })
          }
        }
        continue
      }
      for (const s of entries) {
        const r = run(s)
        if (r.failed) {
          bad.push({ file: relative(siteRoot, f), line: s.line, out: r.out })
          break
        }
      }
    }
  }
  return { n, bad }
}

// ---------- 3. Do nav and sidebar links point to existing pages? ----------

// The dead-link check only looks at links in markdown body text, not nav/sidebar links in `config.mts`.
// One missed shape: a link such as '/learn/', '/reference/', or '/stdlib/' points to a directory page,
// but no such page exists (section home pages are really named /learn/021_index); every check is green while the link 404s.
// Here every config link is checked for existence according to "how VitePress with cleanUrls resolves a file".
function checkNavLinks() {
  const cfg = readFileSync(join(siteRoot, '.vitepress/config.mts'), 'utf8')
  const excluded = new Set(['README.md']) // config srcExclude: these files are never built
  const checked = []
  const bad = []
  for (const m of cfg.matchAll(/link:\s*'([^']+)'/g)) {
    const link = m[1]
    if (/^(https?:|mailto:|#)/.test(link)) continue
    const line = cfg.slice(0, m.index).split('\n').length
    checked.push(link)
    const clean = link.replace(/^\/+/, '').split('#')[0]
    const rel = clean === '' ? 'index.md' : clean.replace(/\/$/, '') + '.md'
    const alt = clean === '' ? null : clean.replace(/\/$/, '') + '/index.md'
    const hit = existsSync(join(siteRoot, rel)) || (alt && existsSync(join(siteRoot, alt)))
    if (!hit || excluded.has(rel)) bad.push({ line, link, want: rel })
  }
  return { checked: checked.length, bad }
}

// ---------- 4. Numbers agree across source, site, and docs ----------

// Hard-coded numbers on the site: keyword and built-in name counts on the syntax cheat sheet and home page, standard library member count on the overview page,
// Facts field count and starting line on the design trade-offs page. Each has one authoritative source in the source tree:
// the keyword table is init in internal/lexer (two strings.Fields calls), Facts is the struct in check.go,
// and group.action names come from stdFuncs in check/expr.go. Change one without the other and readers see a wrong number.

const NL = String.fromCharCode(10)
const CR = String.fromCharCode(13)
const TAB = String.fromCharCode(9)

function linesOf(text) {
  return text.split(NL)
}

function readRepo(rel) {
  return readFileSync(join(repoRoot, rel), 'utf8').split(CR).join('')
}

// keywordsIn counts the two strings.Fields lists in internal/lexer: the first is keywords, the second is built-in names.
function keywordsIn(src) {
  const out = []
  for (const m of src.matchAll(/strings\.Fields\(([\s\S]*?)\)\s*\{/g)) {
    const words = [...m[1].matchAll(/"([^"]*)"/g)].map((x) => x[1]).join(' ').split(/\s+/).filter(Boolean)
    out.push(words.length)
  }
  return out
}

// factsShape starts at `type Facts struct {` in check.go and counts up to the lone `}`:
// only exported fields (uppercase initial) are counted, and the start line is 1-based.
function factsShape(src) {
  const lines = linesOf(src)
  const at = lines.findIndex((l) => l.startsWith('type Facts struct {'))
  if (at < 0) return null
  const fields = []
  for (let i = at + 1; i < lines.length; i++) {
    if (lines[i] === '}') break
    if (!lines[i].startsWith(TAB)) continue
    const m = /^([A-Z][A-Za-z0-9_]*)\s+/.exec(lines[i].slice(1))
    if (m) fields.push(m[1])
  }
  return { start: at + 1, count: fields.length, fields }
}

// stdFuncCount counts the `"group.action":` entries in the stdFuncs table.
function stdFuncCount(src) {
  const at = src.indexOf('var stdFuncs = map[string]stdSig{')
  if (at < 0) return -1
  const end = src.indexOf(NL + '}' + NL, at)
  const body = src.slice(at, end)
  return linesOf(body).filter((l) => l.startsWith(TAB) && /^"[a-z_]+\.[a-z_0-9]+":/.test(l.slice(1))).length
}

function checkCounts() {
  const [keywords, reserved] = keywordsIn(readRepo('compiler/internal/lexer/lexer.go'))
  const facts = factsShape(readRepo('compiler/internal/check/check.go'))
  const actions = stdFuncCount(readRepo('compiler/internal/check/expr.go'))

  const syntax = readFileSync(join(siteRoot, 'reference/034_syntax.md'), 'utf8')
  const index = readFileSync(join(siteRoot, 'index.md'), 'utf8')
  const stdlib = readFileSync(join(siteRoot, 'stdlib/044_index.md'), 'utf8')
  const design = readFileSync(join(siteRoot, 'about/064_design.md'), 'utf8')

  const bad = []
  const same = (file, what, doc, want) => {
    if (doc !== want) bad.push({ file, what, doc, want })
  }

  // The syntax cheat-sheet sentence states keywords, built-in names, and their sum together.
  const mKw = /(\d+) 个关键字和 (\d+) 个内建标识符（合计 (\d+) 个）/.exec(syntax)
  if (!mKw) {
    bad.push({ file: 'reference/034_syntax.md', what: '关键字那一句', doc: '没找到', want: `${keywords} + ${reserved}` })
  } else {
    same('reference/034_syntax.md', '关键字个数', Number(mKw[1]), keywords)
    same('reference/034_syntax.md', '内建名称个数', Number(mKw[2]), reserved)
    same('reference/034_syntax.md', '两者之和', Number(mKw[3]), keywords + reserved)
  }
  const mIndex = /(\d+) 个关键字、/.exec(index)
  if (!mIndex) bad.push({ file: 'index.md', what: '首页那句关键字个数', doc: '没找到', want: keywords })
  else same('index.md', '关键字个数', Number(mIndex[1]), keywords)

  const mActions = /写成 `组名\.动作` 的一共 (\d+) 个/.exec(stdlib)
  if (mActions) same('stdlib/044_index.md', '组名动作个数', Number(mActions[1]), actions)

  const mFacts = /check\.go` 第 (\d+) 行起，共 (\d+) 个字段/.exec(design)
  if (mFacts) {
    if (!facts) {
      bad.push({ file: 'compiler/internal/check/check.go', what: 'Facts 结构体', doc: '没找到', want: 'type Facts struct' })
    } else {
      same('about/064_design.md', 'Facts 起始行', Number(mFacts[1]), facts.start)
      same('about/064_design.md', 'Facts 字段数', Number(mFacts[2]), facts.count)
    }
  }

  // Retired wording: it must not reappear anywhere in the site prose (the term was unified as "read-only borrow").
  for (const f of walk(siteRoot)) {
    const text = readFileSync(f, 'utf8').split(CR).join('')
    linesOf(text).forEach((line, i) => {
      if (line.includes('只读引用')) bad.push({ file: relative(siteRoot, f), line: i + 1, what: '旧说法"只读引用"', doc: '出现了', want: '一处都不该有' })
    })
  }
  return { keywords, reserved, actions, facts, bad }
}

// ---------- Run ----------

const mdFiles = [...walk(siteRoot)]
const tmp = mkdtempSync(join(tmpdir(), 'nf-site-'))
try {
  const h = checkHighlight(mdFiles, tmp)
  const e = checkExamples(mdFiles, tmp)
  const v = checkNavLinks()
  const c = checkCounts()

  console.log(`高亮对照：比了 ${h.checked} 段代码块`)
  for (const b of h.bad) {
    console.log(`  ✗ ${b.file}:${b.line}\n      站点 ${b.js}\n      编译器 ${b.go}`)
  }
  console.log(`例子检查：跑了 ${e.n} 组（nf 块要过检查，nf-bad 块要被拦）`)
  for (const b of e.bad) {
    console.log(`  ✗ ${b.file}:${b.line}\n${b.out.split('\n').map((l) => '      ' + l).join('\n')}`)
  }
  console.log(`导航与侧栏：比了 ${v.checked} 条 config 里的 link，${v.bad.length} 条站上没有页面`)
  console.log(`数字核对：关键字 ${c.keywords} 个、内建名称 ${c.reserved} 个、组名动作 ${c.actions} 个、Facts ${c.facts ? c.facts.count + ' 个字段（' + c.facts.start + ' 行起）' : '没读到'}`)
  for (const b of c.bad) {
    const at = b.line ? `:${b.line}` : ''
    console.log(`  ✗ ${b.file}${at}  ${b.what}：文档 ${b.doc}，源码 ${b.want}`)
  }
  for (const b of v.bad) {
    console.log(`  ✗ .vitepress/config.mts:${b.line}  link '${b.link}' → 站上找不到 ${b.want}`)
  }
  const fails = h.bad.length + e.bad.length + v.bad.length + c.bad.length
  if (fails === 0) console.log('全部对齐：高亮器与编译器同一套记号，站上每个例子都过了编译器检查，每条导航都落在存在的页面上，写死的数字与源码逐项一致。')
  else console.log(`共 ${fails} 处不对。`)
  process.exitCode = fails === 0 ? 0 : 1
} finally {
  rmSync(tmp, { recursive: true, force: true })
}
