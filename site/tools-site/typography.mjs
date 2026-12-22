// Typography check for Chinese markdown: every site page plus `docs/`, two READMEs, and `CHANGELOG.md`; it calls zhlint,
// with the file list expanded by this script itself.
// The npm scripts run through cmd on Windows, where globbing and sed are unreliable, so the list cannot be handed to the shell.
//
// Run: node tools-site/typography.mjs           report only
//      node tools-site/typography.mjs --fix    apply automatic fixes
//
// Call zhlint one file at a time; passing the whole list at once reports only the first bad file in practice,
// swallowing later errors, so "0 violations" would be a false result.
//
// The config is .zhlintrc at the repository root; three rules are disabled to match site prose: keep square and curly brackets half-width,
// do not pad around parentheses; full-width quotes `“……”` sit directly against Han characters with no outer spaces; when a bold subheading ends with a period,
// the following space is a markdown paragraph break (`**note.** text`), not a typography space.
import { spawnSync } from 'node:child_process'
import { existsSync, readdirSync, readFileSync, statSync, writeFileSync } from 'node:fs'
import { dirname, join, resolve, sep } from 'node:path'
import { fileURLToPath } from 'node:url'

const here = dirname(fileURLToPath(import.meta.url))
const siteRoot = resolve(here, '..')
const repoRoot = resolve(siteRoot, '..')
const fix = process.argv.includes('--fix')

// zhlint expects paths relative to the repository root using forward slashes: site/learn/021_index.md
const rel = (f) => f.slice(repoRoot.length + 1).split(sep).join('/')

function* walk(dir) {
  for (const name of readdirSync(dir)) {
    if (name === 'node_modules' || name === '.vitepress' || name.startsWith('.')) continue
    const p = join(dir, name)
    if (statSync(p).isDirectory()) yield* walk(p)
    else if (name.endsWith('.md')) yield p
  }
}

// site/README.md is a repository directory description, not a web page: it references paths outside srcDir and is not part of the build
const siteFiles = [...walk(siteRoot)].filter((f) => !f.endsWith('README.md'))

// The other Chinese markdown files outside the site: `docs/` (locally kept technical documents), two
// READMEs, and the changelog. They are outside the vitepress build, no tool had checked their typography
// before, and one run found over two hundred issues. The day-by-day development notes in the
// repository are excluded: historical entries keep their original wording, and zhlint reports a false "unmatched parenthesis" on half-width parentheses in link text, causing more noise than signal.
const extraFiles = []
for (const rel of ['README.zh-CN.md', 'CHANGELOG.zh-CN.md', 'vscode/README.md', 'webtest/README.md']) {
  if (existsSync(join(repoRoot, rel))) extraFiles.push(join(repoRoot, rel))
}
if (existsSync(join(repoRoot, 'docs'))) {
  for (const n of readdirSync(join(repoRoot, 'docs'))) if (n.endsWith('.md')) extraFiles.push(join(repoRoot, 'docs', n))
}
const files = [...siteFiles, ...extraFiles]

// A global zhlint on Windows is a .cmd shim and must go through the shell; that means assembling one
// command line, with each path quoted. Paths contain no special characters beyond quotes and spaces (true in this repository).
function runZhlint(args) {
  const command = ['zhlint', ...args.map((a) => `"${a}"`)].join(' ')
  return spawnSync(command, { cwd: repoRoot, shell: true, encoding: 'utf8' })
}

if (fix) {
  for (const f of files) {
    const before = readFileSync(f, 'utf8')
    runZhlint([rel(f), '--fix'])
    const now = readFileSync(f, 'utf8')
    const cleaned = now.replace(/ ([“「『])/g, '$1').replace(/([”」』]) /g, '$1')
    if (cleaned !== now) writeFileSync(f, cleaned, 'utf8')
    if (before !== readFileSync(f, 'utf8')) console.log('修过', rel(f))
  }
}

const total = (out) => {
  const found = /Found (\d+) error/.exec(out)
  return found ? Number(found[1]) : 0
}

let bad = 0
for (const f of files) {
  const run = runZhlint([rel(f)])
  const out = `${run.stdout || ''}${run.stderr || ''}`
  const n = total(out)
  if (!n) continue
  bad += n
  console.log(`\n✗ ${rel(f)}  ${n} 处`)
  for (const l of out.split('\n')) {
    const m = /\.md:(\d+):(\d+) - (.*)$/.exec(l.trim())
    if (m) console.log(`    第 ${m[1]} 行第 ${m[2]} 列：${m[3]}`)
  }
}

if (bad) {
  console.log(`\n排版检查：${files.length} 份文件，${bad} 处违规。`)
  process.exitCode = 1
} else {
  console.log(`排版检查：${files.length} 份文件，0 处违规。`)
}
