// Nef syntax highlighting: token rules match SPEC §7 (keywords, reserved names, literals, both comment forms, operators).
//
// This file and compiler/internal/lexer share one token model;
// site/tools-site/check-highlight.mjs aligns the two token streams item by item, so changing one side breaks the other.

const KEYWORDS = new Set(
  ('let const method struct class interface enum type import export shared base this new return ' +
    'as is throw try catch if else while for in until switch default break continue true false null').split(/\s+/)
)

// This list matches the `Reserved` set in compiler/internal/lexer/lexer.go one for one (33 entries):
// a missing name would land in different categories on the two sides and check-site.mjs would report it at once.
const RESERVED = new Set(
  ('boolean int float byte unicode string object list dict hashset Calendar Json Bytes bytes ' +
    'Socket Listener Process ProcessResult Response Thread HttpStream FileReader length exit ' +
    'console text number math time file path environment regular_expression json net http process thread args').split(/\s+/)
)

const OPS = [
  '==', '!=', '<=', '>=', '&&', '||', '++', '--', '<<', '>>',
  '+', '-', '*', '/', '%', '!', '=', '<', '>', '&', '|', '^', '~', '@',
  '(', ')', '{', '}', '[', ']', ':', ',', ';', '.'
]

const isDigit = (c) => c >= '0' && c <= '9'
const isHex = (c) => isDigit(c) || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')
const isNameStart = (c) => c === '_' || c === '$' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
const isNamePart = (c) => isNameStart(c) || isDigit(c)

export function escapeHtml(s) {
  return s
    .replace(/&/g, '&amp;')
    .replace(/</g, '&lt;')
    .replace(/>/g, '&gt;')
    .replace(/\{/g, '&#123;')
    .replace(/\}/g, '&#125;')
}

// tokenize returns {kind, text}: kind uses the same type names as nf.exe tokens (nl/name/num/str/char/op),
// except that keywords, reserved names, and comments are separated out here for coloring.
export function tokenize(src) {
  const out = []
  const push = (kind, text) => out.push({ kind, text })
  let i = 0
  while (i < src.length) {
    const c = src[i]

    if (c === '\n') { push('nl', c); i++; continue }
    if (c === ' ' || c === '\t' || c === '\r') {
      let j = i
      while (j < src.length && (src[j] === ' ' || src[j] === '\t' || src[j] === '\r')) j++
      push('plain', src.slice(i, j)) // Inline whitespace is not colored on its own, but must stay in the output.
      i = j
      continue
    }

    if (c === '/' && src[i + 1] === '/') {
      let j = i
      while (j < src.length && src[j] !== '\n') j++
      push('comment', src.slice(i, j))
      i = j
      continue
    }
    if (c === '/' && src[i + 1] === '*') {
      let j = i + 2
      while (j < src.length && !(src[j] === '*' && src[j + 1] === '/')) j++
      push('comment', src.slice(i, Math.min(j + 2, src.length)))
      i = j + 2
      continue
    }

    if (c === '$' && src[i + 1] === '"') {
      let j = i + 2
      let depth = 0
      while (j < src.length && src[j] !== '\n') {
        const ch = src[j]
        if (ch === '\\') { j += 2; continue }
        if (depth === 0 && ch === '"') break
        if (ch === '{') {
          if (depth === 0 && src[j + 1] === '{') { j += 2; continue }
          depth++
        } else if (ch === '}') {
          if (depth === 0 && src[j + 1] === '}') { j += 2; continue }
          if (depth > 0) depth--
        } else if (depth > 0 && ch === '"') {
          j++
          while (j < src.length && src[j] !== '"' && src[j] !== '\n') {
            if (src[j] === '\\') j++
            j++
          }
        }
        j++
      }
      push('interp', src.slice(i, j + 1))
      i = j + 1
      continue
    }

    if (isNameStart(c)) {
      let j = i
      while (j < src.length && isNamePart(src[j])) j++
      const word = src.slice(i, j)
      push(KEYWORDS.has(word) ? 'keyword' : RESERVED.has(word) ? 'reserved' : 'name', word)
      i = j
      continue
    }

    if (isDigit(c)) {
      let j = i
      if (c === '0' && (src[i + 1] === 'x' || src[i + 1] === 'X')) {
        j = i + 2
        while (j < src.length && (isHex(src[j]) || src[j] === '_')) j++
      } else {
        while (j < src.length && (isDigit(src[j]) || src[j] === '_')) j++
        if (src[j] === '.' && isDigit(src[j + 1])) {
          j++
          while (j < src.length && (isDigit(src[j]) || src[j] === '_')) j++
        }
        if (src[j] === 'e' || src[j] === 'E') {
          let k = j + 1
          if (src[k] === '+' || src[k] === '-') k++
          if (isDigit(src[k])) {
            j = k
            while (j < src.length && (isDigit(src[j]) || src[j] === '_')) j++
          }
        }
      }
      push('num', src.slice(i, j))
      i = j
      continue
    }

    if (c === '"' || c === "'") {
      let j = i + 1
      while (j < src.length && src[j] !== c && src[j] !== '\n') {
        if (src[j] === '\\') j++
        j++
      }
      push(c === '"' ? 'str' : 'char', src.slice(i, j + 1))
      i = j + 1
      continue
    }

    const op = OPS.find((o) => src.startsWith(o, i))
    if (op) { push('op', op); i += op.length; continue }

    push('plain', c)
    i++
  }
  return out
}

const CLS = {
  keyword: 'k', reserved: 'r', name: 'n', num: 'num', str: 's', interp: 's', char: 'c',
  comment: 'cm', op: 'o'
}

export function highlightNef(code) {
  let html = '<span class="nef-code" v-pre>'
  for (const t of tokenize(code)) {
    const body = escapeHtml(t.text)
    if (t.kind === 'nl' || t.kind === 'plain') { html += body; continue }
    const c = CLS[t.kind]
    html += c ? `<span class="${c}">${body}</span>` : body
  }
  return html + '</span>'
}
