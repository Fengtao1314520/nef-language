// example-groups.mjs defines the grouping rules for site examples; this is the single source of truth.
//
// It lives on its own because `check-site.mjs` (whether code passes the compiler) and `make-ledger.mjs` (whether the claimed output
// matches a real run) both need to reconstruct fenced blocks as either "a standalone example" or "a multi-file project". Writing the rule twice
// would drift: the ledger once recorded every example with an import as "a cross-file example that cannot run alone",
// while the checker was already running it in a synthesized project.
//
// Rules (matching the site's convention for multi-file examples: `import` uses / and is case-sensitive):
// - A block with `// xxx.nf` at the top is one piece of a project;
// - Consecutive named blocks belong to the same project; **a repeated name starts a new project here**—two consecutive projects on the site
//   often both use `main.nf` as the entry file, and without splitting them the later `main.nf` would overwrite the earlier one;
// - The unnamed block immediately after named blocks is that project's entry file and closes the group;
// - Every other block is a standalone example;
// - A named block after a closed group starts the next project, but if its `import` name appeared in the previous group,
//   that piece is **borrowed** into the new project (copied, not moved; both examples must still run on their own).
//
// Package examples add one case: `nf.json` cannot contain comments (it is read by json.Unmarshal), so that piece's name
// cannot be written at the top of the block as in `.nf`; it must go on the fence instead—write `json libs/greet/nf.json`, the highlighter still
// recognizes the language as `json`, and the name is the second token, invisible when rendered. It joins the preceding piece in the same project;
// when placed first (showing the manifest before the code) it forms its own group, with the following code block merged into that group, and that code
// decides whether the group passes the check or is rejected.

import { readdirSync, readFileSync, statSync } from 'node:fs'
import { join } from 'node:path'

// blocks extracts every fenced block from a markdown file: lang is the fence token, file is the second token after it
// (only `json libs/greet/nf.json` uses file), and line/end are 1-based line numbers.
// The trailing newline of body is preserved—the highlight comparison uses the version with that newline.
export function blocks(md) {
  const out = []
  const lines = md.split('\n')
  for (let i = 0; i < lines.length; i++) {
    const m = /^```(\S*)(?:\s+(\S*))?\s*$/.exec(lines[i])
    if (!m) continue
    const body = []
    let j = i + 1
    while (j < lines.length && !/^```\s*$/.test(lines[j])) { body.push(lines[j]); j++ }
    out.push({ lang: m[1], file: m[2] ?? '', body: body.join('\n') + '\n', line: i + 1, end: j + 1 })
    i = j
  }
  return out
}

// importsOf returns the file names imported by a block (the x.nf in `import { a } from "./x.nf"`).
function importsOf(body) {
  const out = []
  for (const m of body.matchAll(/^\s*import\s[^\n]*?from\s+"([^"]+)"/gm)) {
    out.push(m[1].replace(/^(\.\/)+/, ''))
  }
  return out
}

export function groupsOf(md) {
  const groups = []
  let open = null
  for (const b of blocks(md)) {
    if (b.lang === 'json' && /^[\w./-]+\.json$/.test(b.file)) {
      const item = { name: b.file, body: b.body, line: b.line, data: true }
      if (open && !open.closed) {
        open.items.push(item)
      } else {
        open = { bad: null, closed: false, items: [item] }
        groups.push(open)
      }
      continue
    }
    if (b.lang !== 'nf' && b.lang !== 'nf-bad') continue
    const bad = b.lang === 'nf-bad'
    const m = /^\s*\/\/\s*([\w./-]+\.nf)\b/.exec(b.body)
    if (m) {
      const joins = open && (open.bad === null || open.bad === bad) && !open.closed && !open.items.some((it) => it.name === m[1])
      if (joins) {
        if (open.bad === null) open.bad = bad
        open.items.push({ name: m[1], body: b.body, line: b.line })
      } else {
        open = { bad, closed: false, items: [{ name: m[1], body: b.body, line: b.line }] }
        groups.push(open)
      }
      continue
    }
    if (/^\s*\/\/\s*$/.test(b.body)) continue // Empty examples are skipped.
    if (open && !open.closed && open.items.length > 0 && (open.bad === null || open.bad === bad)) {
      if (open.bad === null) open.bad = bad
      open.closed = true
      open.items.push({ name: 'entry.nf', body: b.body, line: b.line })
      continue
    }
    groups.push({ bad, closed: true, items: [{ name: null, body: b.body, line: b.line }] })
  }

  // Borrowing: if this group imports a name that appeared in another group, copy that piece in.
  // Copy, do not move—each side runs independently. Repeat until no new pieces are added (a borrowed piece may import another one).
  for (const g of groups) {
    for (let pass = 0; pass < 4; pass++) {
      const missing = []
      for (const it of [...g.items]) {
        for (const nm of importsOf(it.body)) {
          if (!g.items.some((x) => x.name === nm) && !missing.includes(nm)) missing.push(nm)
        }
      }
      if (missing.length === 0) break
      let got = false
      for (const nm of missing) {
        const src = groups.find((o) => o !== g && o.bad === g.bad && o.items.some((it) => it.name === nm))
        if (!src) continue
        const it = src.items.find((x) => x.name === nm)
        g.items.unshift({ name: it.name, body: it.body, line: it.line, borrowed: true })
        got = true
      }
      if (!got) break
    }
  }
  return groups
}

// isEntry identifies the entry file: it is an entry only when no other source file in the directory imports it.
// Check every level (in package examples `libs/greet/greet.nf` imports another piece inside its own package), comparing only `.nf`—
// `nf.json` is a manifest and imports nothing.
export function isEntry(dir, name) {
  for (const rel of sources(dir)) {
    if (rel === name) continue
    const src = readFileSync(join(dir, rel), 'utf8')
    if (src.includes(`"${name}"`) || src.includes(`"./${name}"`)) return false
  }
  return true
}

function sources(dir, prefix = '') {
  const out = []
  for (const e of readdirSync(dir, { withFileTypes: true })) {
    if (e.isDirectory()) out.push(...sources(join(dir, e.name), prefix + e.name + '/'))
    else if (e.isFile() && e.name.endsWith('.nf')) out.push(prefix + e.name)
  }
  return out
}

// walk collects all markdown files under the site directory, skipping dependencies and hidden directories.
export function* walk(dir) {
  for (const name of readdirSync(dir)) {
    if (name === 'node_modules' || name === '.vitepress' || name.startsWith('.')) continue
    const p = join(dir, name)
    if (statSync(p).isDirectory()) yield* walk(p)
    else if (p.endsWith('.md')) yield p
  }
}
