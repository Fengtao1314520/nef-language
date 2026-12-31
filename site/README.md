# Nef 官网

这是 Nef 语言文档站的源码目录，基于 VitePress 构建。`index.md` 为站点首页，其余内容按六个板块分布在各自子目录中。

## 依赖

站点需要 Node.js（开发环境与验证版本为 v24.18.0），直接依赖仅包含 `vitepress` 与 `markdownlint-cli2`，具体版本见 `package.json`。由于检查脚本会调用编译器验证文档中的代码示例，它会在仓库根目录查找 `nf.exe`（Windows）或 `nf`（其他系统）。如果你修改过编译器源码，请先重新编译：

```text
cd compiler
go build -o ../nf.exe ./cmd/nf
```

## 开发

```text
npm install
npm run dev
```

启动后终端会打印本地访问地址，修改 Markdown 正文支持热更新。

## 构建与部署

```text
npm run build
npm run preview -- --port 5200 --host 127.0.0.1
```

`npm run build` 会将纯静态产物输出到 `.vitepress/dist`。部署通过 GitHub Pages 自动完成：当 `main` 分支有推送时，`.github/workflows/deploy.yml` 会自动构建并发布到仓库名对应的子路径下。

路径前缀由环境变量 `BASE_PATH` 控制（由 `config.mts` 读取）：工作流会自动将其设为 `/仓库名/`；如果部署在自定义根域名下，留空即可。你也可以在本地通过 `BASE_PATH=/nef/ npm run build` 预览子路径构建效果，并用 `npm run preview` 启动本地预览。

## 内容检查

```text
npm run check
npm run ledger
npm run rhythm
npm run names
npm run verify    # check + ledger + rhythm + structure + typography + names + build
```

| 脚本 | 查什么 |
| --- | --- |
| `check` | 检查高亮词法单元表与编译器词法单元（token）流是否一致；验证合法示例可编译、错误示例会被拒绝；检查导航和侧栏链接目标是否存在 |
| `ledger` | 将示例编译为可执行文件并运行，把实际输出与正文标注的预期逐行比对，结果写入 `核对清单.json` |
| `rhythm` | 检查段落长度与禁用词汇，并确认正文未混入开发进度描述 |
| `structure` | 通过 markdownlint 检查标题层级、表格列数、断行与行首制表符（配置在 `.markdownlint-cli2.jsonc`） |
| `typography` | 通过 zhlint 检查中文排版规范，包括中英文与引号间距、全角半角标点（配置在仓库根 `.zhlintrc`） |
| `names` | 检查页面一级标题、侧栏/导航文字与正文内部链接文字是否一致（教程允许“第 N 课：”前缀，顶部六个板块名不要求对应某页标题） |
| `build` | 构建站点并检查正文中的相对链接 |

文档支持五种代码块标记：`nf`、`nf-bad`、`nf-frag`、`nef` 和 `text`，具体校验规则实现在 `tools-site/check-site.mjs` 中。`tools-site/` 目录共包含五个自写检查脚本（`check`、`ledger`、`rhythm`、`typography`、`names`）；`structure` 由 markdownlint 负责，`build` 由 VitePress 负责。

此外，`make-third-party.mjs`（通过 `npm run third-party` 运行）用于重新生成 `public/third-party-licenses.txt`，记录站点发布物中前端依赖的许可与版权声明。每次依赖变更后请重新运行一次。

## 目录

```text
index.md              首页
learn/    021–032     教程：第 0 课加 11 课
reference/ 033–043    语法与语义参考，034 是语法速查，043 是术语表
stdlib/   044–058、067、069 标准库：总览一页，十六组每组一页（`number` 与 `math` 合成一页）
tools/    059–061     命令行工具、错误信息索引、编辑器与调试
libs/     062–063     用 Nef 编写的外部库：web_test 与 test_run
about/    064–066、068 设计取舍、许可与商标、版本与兼容、已知限制
tools-site/           五个自写检查脚本（`check`、`ledger`、`rhythm`、`typography`、`names`）、一份给 `check` 与 `ledger` 共用的例子分堆规则、一份生成第三方许可清单的 `make-third-party.mjs`
.vitepress/           站点配置与主题（config.mts、theme/）
public/               favicon、logo、`third-party-licenses.txt`、`inter-font-license.txt` 等原样拷进产物的文件
```

文件名前的数字决定阅读顺序，每个目录占用一段连续编号。新增页面时，请将文件放入对应目录并延续末尾编号，同时在 `config.mts` 的导航与侧栏中登记。站点不设目录汇总页，因此链接必须指向具体页面，例如 `/learn/021_index`。

## 写内容时

侧栏标题与页面一级标题必须保持一致，写作时请留意以下原则：

- 每页聚焦一个主题，超出范围的内容留给后续课程或参考页。
- 报错示例中的 `// 报：……` 注释必须原样引用编译器输出，不要凭记忆改写。
- 不要在正文中写入开发进度、内部文档章节编号、仓库外未公开文档或内部决定编号。
- 不要写入会随迭代频繁变动的统计数（例如测试条数、报错总数或页面数量）。
- 避免使用仓库内部习惯用语与套话（具体禁用词表见 `tools-site/rhythm.mjs`；行内代码中的编译器原文不受此限制）。
- 语言规则以 `reference/` 目录下的页面为准，排版与节奏检查规则见 `tools-site/rhythm.mjs`。

## 许可

本站文档文字适用 CC BY 4.0，全文见本目录的 `LICENSE`（出处见 `nef-licensing/LICENSE-DOCS.md`）。代码适用 Apache-2.0 加输出例外，全文见仓库根目录的 `LICENSE` 与 `NOTICE`。
