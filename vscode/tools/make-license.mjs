// make-license.mjs copies LICENSE, LICENSE-EXCEPTION, and NOTICE from the repository root into the
// extension before packaging and deletes them again afterwards.
// Why include them: `vsce package` warns if LICENSE is missing, and the extension detail page would
// have an empty license field. NOTICE is a second reason: the extension carries the third-party
// dependency `vscode-languageclient`, whose attribution in the root NOTICE must travel with this
// distribution. Why delete them after use: the license texts have one source at the repository root,
// and copies left in the extension directory make it hard to tell which one is current over time.
// Delete with `--clean`.
import { copyFileSync, existsSync, rmSync, statSync } from 'node:fs'
import { dirname, join, resolve } from 'node:path'
import { fileURLToPath } from 'node:url'

const here = dirname(fileURLToPath(import.meta.url))
const extRoot = resolve(here, '..')
const repoRoot = resolve(extRoot, '..')

const pairs = [
  { source: join(repoRoot, 'LICENSE'), out: join(extRoot, 'LICENSE') },
  { source: join(repoRoot, 'LICENSE-EXCEPTION'), out: join(extRoot, 'LICENSE-EXCEPTION') },
  { source: join(repoRoot, 'NOTICE'), out: join(extRoot, 'NOTICE') },
]

if (process.argv.includes('--clean')) {
  for (const { out } of pairs) {
    rmSync(out, { force: true })
  }
  console.log('扩展里那三份许可、例外与署名副本已删掉，全文仍只有仓库根那三份')
  process.exit(0)
}

for (const { source, out } of pairs) {
  if (!existsSync(source)) {
    console.error(`找不到 ${source}：许可全文应该放在仓库根`)
    process.exit(1)
  }
  copyFileSync(source, out)
  console.log(`已拷进扩展：${out} ${statSync(out).size} 字节，来自 ${source}`)
}
