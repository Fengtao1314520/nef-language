// make-icon.mjs renders the site's brand graphic into the PNG icon VS Code needs.
//
// The graphic has one source, `site/public/favicon.svg`: this script draws nothing new and keeps no
// second source file; editing that SVG and rerunning the command syncs it (npm run package does this itself).
import { readFileSync, writeFileSync, mkdirSync } from 'node:fs'
import { dirname, join, resolve } from 'node:path'
import { fileURLToPath } from 'node:url'
import { createRequire } from 'node:module'

const require = createRequire(import.meta.url)
const { Resvg } = require('@resvg/resvg-js')

const here = dirname(fileURLToPath(import.meta.url))
const extRoot = resolve(here, '..')
const repoRoot = resolve(extRoot, '..')

const source = join(repoRoot, 'site', 'public', 'favicon.svg')
const out = join(extRoot, 'images', 'icon.png')
const outIco = join(extRoot, 'images', 'icon.ico')

// VS Code requires at least 128×128; 256 covers the largest display size in the sidebar and extension page.
const svg = readFileSync(source, 'utf8')
const png = new Resvg(svg, { fitTo: { mode: 'width', value: 256 } }).render().asPng()

if (png.length === 0) {
  console.error('切出来的图标是空的，检查 ' + source)
  process.exit(1)
}
mkdirSync(dirname(out), { recursive: true })
writeFileSync(out, png)

// The SVG viewBox is 64 square, so 256 is exactly four times that; the output must really be 256 per side.
const width = png.readUInt32BE(16)
const height = png.readUInt32BE(20)
if (width !== 256 || height !== 256) {
  console.error(`图标尺寸不对：想要 256×256，得到 ${width}×${height}`)
  process.exit(1)
}
console.log(`图标已切出：${out} ${width}×${height}，${png.length} 字节，来自 ${source}`)

// Windows wants an .ico for nf.exe (and some shells still do not accept PNG data for small
// sizes). The release step embeds this file with compiler/internal/tools/winres. Every size is
// rendered from the same SVG, so the compiler, the extension and the site share one graphic.
const sizes = [16, 24, 32, 48, 64, 128, 256]
const pages = sizes.map((size) => ({ size, data: new Resvg(svg, { fitTo: { mode: 'width', value: size } }).render().asPng() }))
const header = Buffer.alloc(6 + 16 * pages.length)
header.writeUInt16LE(0, 0)
header.writeUInt16LE(1, 2)
header.writeUInt16LE(pages.length, 4)
let offset = header.length
for (let i = 0; i < pages.length; i++) {
  const { size, data } = pages[i]
  const at = 6 + 16 * i
  header.writeUInt8(size === 256 ? 0 : size, at)
  header.writeUInt8(size === 256 ? 0 : size, at + 1)
  header.writeUInt8(0, at + 2)
  header.writeUInt8(0, at + 3)
  header.writeUInt16LE(1, at + 4)
  header.writeUInt16LE(32, at + 6)
  header.writeUInt32LE(data.length, at + 8)
  header.writeUInt32LE(offset, at + 12)
  offset += data.length
}
writeFileSync(outIco, Buffer.concat([header, ...pages.map((p) => p.data)]))
console.log(`ico 已切出：${outIco} ${pages.length} 档（${sizes.join('/')}），${offset} 字节`)
