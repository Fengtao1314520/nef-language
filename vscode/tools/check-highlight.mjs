// check-highlight.mjs runs this grammar through the real TextMate engine (the one VS Code uses)
// and verifies that highlighting really distinguishes forms: a wrong regex, wrong branch order, or a
// block comment swallowing everything after it all fail here on the spot.
// Run: node tools/check-highlight.mjs (or npm run check:scope)
import { createRequire } from 'node:module'
import { readFileSync, readdirSync } from 'node:fs'
import { dirname, join, resolve } from 'node:path'
import { fileURLToPath } from 'node:url'

const require = createRequire(import.meta.url)
const { Registry } = require('vscode-textmate')
const { loadWASM, OnigScanner, OnigString } = require('vscode-oniguruma')

const here = dirname(fileURLToPath(import.meta.url))
const extRoot = resolve(here, '..')
const repoRoot = resolve(extRoot, '..')

const grammarPath = join(extRoot, 'syntaxes', 'nf.tmLanguage.json')
const wasm = readFileSync(join(extRoot, 'node_modules', 'vscode-oniguruma', 'release', 'onig.wasm'))
await loadWASM(wasm.buffer)

const source = JSON.parse(readFileSync(grammarPath, 'utf8'))
const registry = new Registry({
  onigLib: Promise.resolve({
    createOnigScanner: (sources) => new OnigScanner(sources),
    createOnigString: (text) => new OnigString(text),
  }),
  loadGrammar: async (scopeName) => (scopeName === source.scopeName ? source : null),
})
const grammar = await registry.loadGrammar(source.scopeName)

// One source file is split line by line into tokens, carrying block-comment and cross-line text state forward.
function tokenize(text) {
  let ruleStack = null
  const lines = []
  for (const line of text.replace(/\r/g, '').split('\n')) {
    const { tokens, ruleStack: next } = grammar.tokenizeLine(line, ruleStack ?? null)
    ruleStack = next
    lines.push(tokens.map((t) => ({ text: line.substring(t.startIndex, t.endIndex), scopes: t.scopes })))
  }
  return lines
}

const fail = []
let assertions = 0
function expectScope(text, scope) {
  assertions++
  const hits = flat.filter((t) => t.text === text)
  if (hits.length === 0) {
    fail.push(`探针里找不到 ${JSON.stringify(text)} 这一段，高亮没切出来`)
    return
  }
  if (!hits.some((t) => t.scopes.includes(scope))) {
    fail.push(`${JSON.stringify(text)} 的着色档位不对，要 ${scope}，实际是 ${hits.map((t) => t.scopes.join('|')).join(' 或 ')}`)
  }
}

// expectEveryScope requires every occurrence of a text to get the same scope: a definition and a call
// are colored separately and look unrelated on screen. The extracted segment carries leading
// whitespace, which is trimmed before comparison - whitespace is not part of the text, and keeping it
// would miss "a space before the name".
// en: expectEveryScope wants every occurrence of this text in one scope: a definition and its call
// sites coloured apart read as two unrelated things on screen. A slice carries the whitespace in
// front of it, so compare without it - the space is not part of the name, and leaving it in lets an
// occurrence with a space in front slip past.
function expectEveryScope(text, scope) {
  assertions++
  const hits = flat.filter((t) => t.text.trim() === text)
  if (hits.length === 0) {
    fail.push(`探针里找不到 ${JSON.stringify(text)} 这一段，高亮没切出来`)
    return
  }
  const off = hits.filter((t) => !t.scopes.includes(scope))
  if (off.length > 0) {
    fail.push(`${JSON.stringify(text)} 有 ${off.length} 处不在 ${scope}：${off.map((t) => t.scopes.join('|')).join(' 或 ')}`)
  }
}

const probe = [
  'struct UnitsSavePayload {',
  '    cusIncrement:string',
  '}',
  'method build_payload(source_data:Json, scale_id:string):Json {',
  '    return json.empty_object()',
  '}',
  'struct Bag {',
  '    v:int',
  '}',
  'class Cell<Item> {',
  '    v:Item',
  '',
  '    method take<E>(k:E):E {',
  '        return k',
  '    }',
  '}',
  'method twice<Element>(v:Element):Element {',
  '    return v',
  '}',
  'method half(n: int): int {',
  '    let xs: list<int> = [1, 2_000, 0x1F]',
  '    const s: string = "甲\\n乙"',
  '    let c: unicode = 97',
  '    let one: Bag = new Bag { v: 3 }',
  '    let box: Cell<int> = new Cell<int>(v: 3)',
  '    let two: Cell<int> = Cell<int> { v: 4 }',
  '    let k:int = box.take<string>("乙")',
  '    let again:int = half(1) + half(two.v)',
  '    let word:string = twice<string>("丙")',
  '    if n == 0 || !true { return 0 }',
  '    while n <= 3 { n++ }',
  '    let h: dict<string, int> = { "键": 1 }',
  '    let j: Json = json.parse(s)',
  '    let b: bytes = bytes.new(4)',
  '    let sock: Socket = net.connect("127.0.0.1", 9000, 100)',
  '    let door: Listener = net.listen(9000)',
  '    let page: Response = http.get("http://example.com/", 1000)',
  '    console.print(s + s, length(xs), one.v)',
  '    /*块注释',
  '跨两行*/',
  '    return n /*尾巴*/ + half(n)',
  '}',
  '',
].join('\n')

const flat = tokenize(probe).flat()

expectScope('struct', 'keyword.control.nf')
expectScope('method', 'keyword.control.nf')
expectScope('let', 'keyword.control.nf')
expectScope('const', 'keyword.control.nf')
expectScope('new', 'keyword.control.nf')
expectScope('if', 'keyword.control.nf')
expectScope('while', 'keyword.control.nf')
expectScope('return', 'keyword.control.nf')
expectScope('true', 'constant.language.nf')
// User-defined type names and built-in types get different scopes: built-in is storage.type.primitive.nf, user-defined is entity.name.type.
expectScope('int', 'storage.type.primitive.nf')
expectScope('string', 'storage.type.primitive.nf')
expectScope('list', 'storage.type.primitive.nf')
expectScope('dict', 'storage.type.primitive.nf')
expectScope('Json', 'storage.type.primitive.nf')
// `bytes` is both a type name and a group name; the type-name rule appears first in the grammar, so
// it is scoped as a built-in type. In `bytes.new(4)` both names get that scope - a property of this name, not a missing group-name rule.
expectScope('bytes', 'storage.type.primitive.nf')
// Three kinds of names share a scope: both handle kinds and built-in `struct`. `Socket` and `Listener`
// are not values in a container, but they are names in type annotations and are scoped like `Json` and `bytes`.
expectScope('Socket', 'storage.type.primitive.nf')
expectScope('Listener', 'storage.type.primitive.nf')
expectScope('Response', 'storage.type.primitive.nf')
// User-defined types: the declared name, the annotated name, and the one after `new` all get entity.name.type
expectScope('Bag', 'entity.name.type.nf')
expectScope('UnitsSavePayload', 'entity.name.type.nf')
// Declared names and method names are scoped separately: both definition and call of `half` get entity.name.function
expectScope('half', 'entity.name.function.nf')
expectScope('build_payload', 'entity.name.function.nf')
expectScope('xs', 'variable.other.readwrite.nf')
expectScope('one', 'variable.other.readwrite.nf')
// Method parameters get variable.parameter.nf; struct/class field declarations use a distinct property scope.
expectScope('source_data', 'variable.parameter.nf')
expectScope('scale_id', 'variable.parameter.nf')
expectScope('n', 'variable.parameter.nf')
expectScope('cusIncrement', 'variable.other.property.declaration.nf')
expectScope('v', 'variable.other.property.declaration.nf')
expectScope('v', 'variable.other.property.nf')
// Calls after a dot (group functions and user-defined methods) all get entity.name.function
expectScope('print', 'entity.name.function.nf')
expectScope('parse', 'entity.name.function.nf')
expectScope('connect', 'entity.name.function.nf')
expectScope('json', 'support.class.nf')
expectScope('console', 'support.class.nf')
expectScope('length', 'support.function.nf')
expectScope('1', 'constant.numeric.decimal.nf')
expectScope('2_000', 'constant.numeric.decimal.nf')
expectScope('0x1F', 'constant.numeric.hex.nf')
expectScope('==', 'keyword.operator.nf')
expectScope('||', 'keyword.operator.nf')
expectScope('<=', 'keyword.operator.nf')
expectScope('++', 'keyword.operator.nf')
expectScope('=', 'keyword.operator.nf')
// Parentheses, braces, brackets, colons, commas, semicolons, and dots are no longer in the operator
// scope: they are scoped as punctuation.*, which themes usually treat as plain foreground text - that is where an all-one-color screen comes from.
expectScope('}', 'punctuation.section.block.end.nf')
expectScope('{', 'punctuation.section.block.begin.nf')
expectScope('(', 'punctuation.section.parens.begin.nf')
expectScope(')', 'punctuation.section.parens.end.nf')
expectScope('[', 'punctuation.section.brackets.begin.nf')
expectScope(':', 'punctuation.separator.type.nf')
expectScope(',', 'punctuation.separator.comma.nf')
expectScope('.', 'punctuation.accessor.nf')
expectScope('甲', 'string.quoted.double.nf')
expectScope('\\n', 'constant.character.escape.nf')
expectScope('块注释', 'comment.block.nf')
expectScope('跨两行', 'comment.block.nf')
expectScope('尾巴', 'comment.block.nf')
// The generic family: type parameters (`Item`, `E`) and instance names (`Cell`) all get the type-name
// scope, including after `new` and after an annotation. When a pair of angle brackets appears at the
// call site (`box.take<string>(`, `twice<string>(`), the definition and the call must share one scope -
// one cannot be counted as a function and the other as a field.
expectScope('Item', 'entity.name.type.nf')
expectScope('E', 'entity.name.type.nf')
expectScope('Cell', 'entity.name.type.nf')
expectEveryScope('take', 'entity.name.function.nf')
expectEveryScope('twice', 'entity.name.function.nf')
expectScope('box', 'variable.other.readwrite.nf')

// All twelve group names are checked in turn (`bytes` excepted, for the reason above): renaming one
// such as `regex` to `regular_expression` must also fail here.
// `bytes` is not in that list: it is a type name first, and the expectScope above pins which scope it gets.
const groups = ['console', 'text', 'number', 'math', 'time', 'file', 'path', 'environment', 'regular_expression', 'json', 'net', 'http']
const groupProbe = tokenize(groups.join('\n')).flat()
for (const g of groups) {
  assertions++
  const hit = groupProbe.find((t) => t.text === g)
  if (!hit || !hit.scopes.includes('support.class.nf')) {
    fail.push(`组名 ${g} 没进 support.class.nf${hit ? '，实际是 ' + hit.scopes.join('|') : ''}`)
  }
}

// The probe has no line comment, so there is a separate check for it.
const lineComment = tokenize('let n: int = 1 // 到行尾\n')[0]
if (!lineComment.some((t) => t.scopes.includes('comment.line.double-slash.nf'))) {
  fail.push('单行注释没进 comment.line.double-slash.nf')
}
if (lineComment.some((t) => t.text.includes('1') && t.scopes.includes('comment.line.double-slash.nf'))) {
  fail.push('单行注释把前面的代码也吃进去了')
}

// All three sample programs must tokenize completely without crashing: real programs are long
// enough that regex backtracking or unbalanced brackets show up here.
const sampleDir = join(repoRoot, 'samples')
let sampleLines = 0
for (const name of readdirSync(sampleDir).filter((n) => n.endsWith('.nf'))) {
  try {
    sampleLines += tokenize(readFileSync(join(sampleDir, name), 'utf8')).length
  } catch (e) {
    fail.push(`切 samples/${name} 时炸了：${e.message}`)
  }
}

// Enter-indentation rules share the same regex engine as the grammar. A closed list literal must
// not indent the next line: the old pattern excluded `)`, not `]`, and every `[1, 2]` line grew a
// level on Enter.
const lang = JSON.parse(readFileSync(join(extRoot, 'language-configuration.json'), 'utf8'))
const indent = new RegExp(lang.indentationRules.increaseIndentPattern)
for (const [text, want] of [
  ['let xs:list<int> = [1]', false],
  ['let xs:list<int> = [', true],
  ['run.step("open login")', false],
  ['if (x) {', true],
  ['  ]', false],
]) {
  if (indent.test(text) !== want) {
    fail.push(`${JSON.stringify(text)} 的换行缩进判定不对，要 ${want ? '加一级' : '不加'}`)
  }
}

if (fail.length) {
  console.error(`nf 高亮核对不通过（${fail.length} 条）：`)
  for (const f of fail) console.error('  ' + f)
  process.exit(1)
}
console.log(`nf 高亮核对通过：探针 ${flat.length} 段、${assertions + 2} 个档位断言，样例 ${sampleLines} 行全部切完`)
