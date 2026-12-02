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
