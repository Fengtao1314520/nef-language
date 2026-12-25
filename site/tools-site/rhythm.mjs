// Measure each page's writing rhythm: do paragraph lengths alternate, is there a one-sentence
// paragraph, are there too many tables, and does it hit the AI-cliché blacklist. This table is the
// single source for site wording; the separate style guides that used to copy it are gone, so edit here.
//
// Run: node tools-site/rhythm.mjs   (or npm run rhythm)

import { readdirSync, readFileSync, statSync } from 'node:fs'
import { dirname, join, relative, resolve } from 'node:path'
import { fileURLToPath } from 'node:url'

const here = dirname(fileURLToPath(import.meta.url))
const siteRoot = resolve(here, '..')

const banned = [
  // Hype words and internet/corporate jargon that do not belong in official technical documentation.
  // Normal Chinese voice words ("你", "我们", "不仅", "无论是", "注意事项", "规范", etc.) are intentionally allowed.
  '强大', '优雅', '简洁高效', '极致', '开箱即用', '所见即所得',
  '一站式', '深度定制', '高度可定制', '赋能',
  '抓手', '落地', '闭环',
  '痛点', '房产', '带走两句', '试试看', '操心',
  '这一条挡住的是', '代价是另一种自觉', '理由写在规范里',
  // Repository-internal / retired phrasing that readers cannot follow.
  '钉住', '挂上', '挂到', '借看', '只借不交', '写代码的人', '盖穿', '不太顺手', '说清', '讲清', '站上',
  '拆盒', '包交出来', '对外交出', '挂 export', '挂过包',
  '摘出来', '摘下来', '接给', '当场',
  '拿走', '接住',
  '沉淀', '拉通', '打通', '协同', '联动', '洞察', '赛道', '心智', '调性', '战役', '链路', '势能',
  '兜底', '落盘', '收口', '透传', '口径', '对标', '触点', '卡点',
  '§', 'SPEC', '待裁',
]

function* walk(dir) {
  for (const name of readdirSync(dir)) {
    if (name === 'node_modules' || name === '.vitepress' || name.startsWith('.')) continue
    const p = join(dir, name)
    if (statSync(p).isDirectory()) yield* walk(p)
    else if (p.endsWith('.md')) yield p
  }
}

// Only prose paragraphs: skip code blocks, tables, headings, lists, and callouts
function paragraphs(md) {
  const out = []
  let inFence = false
  let cur = []
  // Frontmatter at the top of a file is for the theme, not a reader paragraph, and is excluded from rhythm statistics
  const lines = md.replace(/^---\r?\n[\s\S]*?\r?\n---\r?\n/, '').split('\n')
  const flush = () => {
    if (cur.length) { out.push(cur.join('')); cur = [] }
  }
  for (const line of lines) {
    if (/^```/.test(line)) { inFence = !inFence; flush(); continue }
    if (inFence) { flush(); continue }
    if (/^(#|\||>|```|\s*[-*]\s|\s*$|---)/.test(line)) { flush(); continue }
    cur.push(line.trim())
    if (/[。？！：;]$/.test(line.trim())) flush()
  }
  flush()
  // Inline code loses only the backticks; its content still counts toward length - readers really read those characters.
  // Links count only visible text: readers do not read the URL, so it must not count toward paragraph length.
  return out.map((p) => p.replace(/`/g, '').replace(/\*\*/g, '').replace(/\[([^[\]]*)\]\([^)]*\)/g, '$1'))
}

// The blacklist looks only at prose: literals in code blocks and inline code (paths, sample file names) are not clichés
function proseOnly(md) {
  return md.replace(/```[\s\S]*?```/g, '').replace(/`[^`\n]*`/g, '')
}

function stats(md) {
  const ps = paragraphs(md)
  const lens = ps.map((p) => [...p].length).filter((n) => n > 0).sort((a, b) => a - b)
  const med = lens.length ? lens[Math.floor(lens.length / 2)] : 0
  const short = lens.filter((n) => n <= 40).length
  const longOnes = lens.filter((n) => n > 240).length
  const oneSentence = ps.filter((p) => [...p].length <= 22 && /[。！？：]$/.test(p)).length
  const tableRows = (md.match(/^\|[-\s|:]*\|$/gm) ? 0 : 0) + md.split('\n').filter((l) => /^\|/.test(l)).length
  const callouts = (md.match(/^>\s/gm) || []).length
  const flatNeighbors = lens.filter((n, i) => i > 0 && Math.abs(n - lens[i - 1]) / Math.max(n, lens[i - 1]) < 0.2).length
  const hits = banned.filter((w) => proseOnly(md).includes(w))
  const women = (md.match(/我们/g) || []).length
  return {
    段数: ps.length, 中位: med, 短段比: ps.length ? Math.round(100 * short / ps.length) : 0,
    长段: longOnes, 一句成段: oneSentence, 表格行: tableRows, 提示块: callouts,
    等长相邻: flatNeighbors, 黑名单: hits, 我们: women
  }
}

const rows = []

// Inspect one page's paragraph lengths: node tools-site/rhythm.mjs --dump stdlib/046_text.md
if (process.argv[2] === '--dump') {
  const f = process.argv[3]
  for (const p of paragraphs(readFileSync(join(siteRoot, f), 'utf8'))) {
    console.log(String([...p].length).padStart(4), p)
  }
  process.exit(0)
}
for (const f of walk(siteRoot)) {
  const rel = relative(siteRoot, f).replace(/\\/g, '/')
  const s = stats(readFileSync(f, 'utf8'))
  // Rhythm standards differ by genre: tutorials need breathing paragraphs, while reference pages allow
  // short paragraphs plus tables (measured against MDN and Zig language references). tools/060_errors.md is a "compiler message index" whose body has only a few sentences and is mostly a lookup table, so it counts as a reference page.
  const 教程 = /^learn\/|^index\.md|^tools\/059_cli\.md/.test(rel)
  const problems = []
  // Only guard against genuine walls of text and banned jargon; do not force artificial short-sentence chopping or ban normal pronouns.
  if (s.长段 > (教程 ? 4 : 2)) problems.push(`超过 240 字的段落有 ${s.长段} 处，建议适度分段`)
  if (s.提示块 > 3) problems.push(`提示块 ${s.提示块} 个，建议每页 ≤3`)
  // `site/README.md` is a readme for people browsing the repository; VitePress excludes it from the
  // published site via `srcExclude`, so repository-internal wording like "on the site" is not a violation there.
  if (s.黑名单.length && rel !== 'README.md') problems.push(`套话：${s.黑名单.join('、')}`)
  rows.push({ 页面: rel, ...s, 问题: problems })
}

let worst = 0
for (const r of rows) {
  if (!r.问题.length) continue
  worst++
  console.log(`\n✗ ${r.页面}  段${r.段数} 中位${r.中位} 短${r.短段比}% 长${r.长段} 短句${r.一句成段} 表${r.表格行} 提示${r.提示块}`)
  for (const p of r.问题) console.log(`    - ${p}`)
}
console.log(`\n共 ${rows.length} 页，${worst} 页不达标。`)
process.exitCode = worst === 0 ? 0 : 1
