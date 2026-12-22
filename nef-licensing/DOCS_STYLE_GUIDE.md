# 公开文档写作规范

本规范适用于 Nef 仓库中所有面向外部读者的工程文档，包括 `README.md`、`README.zh-CN.md`、`CHANGELOG.md`、`CHANGELOG.zh-CN.md`、子目录 README 以及发版说明。

无论由人工还是 AI 撰写与修改，均须遵守本规范。

---

## 1. 基本原则：事实优先，零幻觉

1. **只写已核验的事实**：每一条命令、参数、错误码、文件路径、URL、版本号与输出示例，都必须来自仓库源码或实际运行结果，不得凭记忆补全或猜测。
2. **示例代码必须实跑**：写进 README 或文档的可执行代码片段，必须使用当前仓库的 `nf.exe` 实际编译运行，确保输出与文档所写一致。
3. **链接必须真实存在**：所有相对路径与仓库内锚点必须在提交前确认存在；外部 URL 必须由作者确认，不得凭空拼凑域名或页面路径。
4. **不得引用本地私有材料**：公开文档不得出现仅存在于本地的文档路径、内部评审轮次、阶段编号或内部章节号（具体受 `compiler/cmd/nf/public_docs_test.go` 检查）。
5. **用具体事实替代空泛评价**：写出具体做了什么、支持哪几项、耗时或内存从多少变到多少，不用形容词代替信息。

---

## 2. 四类禁用表达

### 2.1 禁用 AI 黑话、营销词与互联网黑话

这些词不提供任何工程信息，只制造空洞感，一律禁止出现在公开文档中：

- **中文禁用词**：赋能、无缝、开箱即用、优雅、强大、极致、一站式、全面、丰富、完善、轻松、简洁高效、一目了然、清晰明了、深度定制、所见即所得、生态闭环、沉淀、拉通、打通、协同、联动、抓手、落地、闭环、兜底、落盘、收口、透传、口径、对标、痛点、赋能。
- **英文禁用词**：`seamless`、`empower`、`leverage`、`blazing fast`、`robust`、`cutting-edge`、`comprehensive`、`out of the box`、`effortless`、`modern`、`sleek`、`paradigm`、`game-changing`、`production-ready`（除非有具体可验证标准）。

| 错误写法 | 正确写法 |
| --- | --- |
| 提供强大的所有权管理，开箱即用，轻松实现高性能开发。 | 编译期按位置确定所有权，无垃圾回收，直接生成独立 x86-64 可执行文件。 |
| Seamless integration with VS Code for an effortless workflow. | Includes a VS Code extension built on `nf lsp` and `nf dap`. |

### 2.2 禁用 AI 自造词汇与非标准术语

不得发明新概念词，不得混用口语化的“教学体”或仓库早期已废弃的说法。站点与文档的禁用词单一真源见 `site/tools-site/rhythm.mjs` 中的 `banned` 列表。

常用术语对照：

| 禁用说法 | 标准术语 |
| --- | --- |
| 拆盒 | 拆箱 |
| 挂 export / 包交出来 / 对外交出 | 导出 / `export` |
| 挂过包 | 导入 / `import` |
| 摘出来 / 摘下来 | 取出（`remove_at` / `take`） |
| 接给 | 赋给 |
| 接住 | 捕获 |
| 当场 | 立即 |

### 2.3 禁用 AI 防御性表述与废话连接词

直接陈述结论，删掉一切垫话、过渡套话与自我总结：

- **中文禁用**：需要注意的是、值得注意的是、值得一提的是、不仅如此、总而言之、综上所述、总的来说、本质上、归根结底、换句话说、简单来说、简言之、在实际开发中、首先，……其次，……、让你专注于……
- **英文禁用**：`It is worth noting that`、`Note that`（非必要告警时）、`Furthermore`、`Moreover`、`In summary`、`In conclusion`、`Essentially`、`Needless to say`、`Let's dive into`。

| 错误写法 | 正确写法 |
| --- | --- |
| 需要注意的是，本编译器目前仅支持 Windows x64。总而言之，它不依赖 C 运行时。 | 目标平台仅支持 Windows x64，不链接 C 运行时。 |
| It is worth noting that `nf build` emits a standalone `.exe`. | `nf build` emits a standalone `.exe`. |

### 2.4 禁用 AI 幻觉话术与模糊敷衍

出现以下模糊表达时，说明写作者没有核对源码，必须查明后再写：

| 模糊敷衍写法 | 处理方式 |
| --- | --- |
| 支持多种常见数据结构 / 多种 HTTP 方法 | 列出确切清单（如 `list`、`dict`、`hashset`；`GET`/`POST`/`PUT`/`DELETE`/`PATCH`/`HEAD`/`OPTIONS`） |
| 性能大幅提升 / 显著降低内存占用 | 给出具体原因或实测数据（如“改为按 4 KiB 分块读取，修复逐字节读取导致的退化”） |
| 按需配置相关参数即可 | 写出确切参数名、默认值与生效行为 |
| 修复了若干已知问题 | 逐条写清具体修复了什么现象或缺陷 |

---

## 3. 各类公开文档的标准写法

### 3.1 README（`README.md` / `README.zh-CN.md`）

目标读者是**第一次打开仓库的外部开发者**。

**标准章节顺序**：

1. **标题与定位**：项目名 + 一句话精准定位 + 精简徽章 + 快捷导航行（官网、Changelog、另一语言版本）。不放手写目录（GitHub 原生提供大纲），不放写死的静态版本号徽章。
2. **示例（Example / 示例）**：10–15 行能直接跑通的代表性代码 + 运行命令与真实输出。
3. **特性（Features / 特性）**：5–6 条带加粗小标题的短条目，只写核心差异点，不与首段重复。
4. **快速开始（Quick Start / 快速开始）**：先给最轻量的使用方式（下载 Release 预编译产物），再给从源码构建与运行示例的命令。
5. **命令行参考（CLI Reference / 命令行参考）**：表格列出全部子命令与一句话作用。
6. **环境要求（Requirements / 环境要求）**：平台、编译器构建依赖、站点/插件构建依赖。
7. **仓库结构（Repository Layout / 仓库结构）**：表格列出顶层目录与职责，须与仓库实际目录一致。
8. **测试（Testing / 测试）**：只写测试入口命令与覆盖范围，不堆砌内部测试实现细则。
9. **文档与参与贡献（Documentation & Contributing）**：指向文档站、版本策略、Changelog 与 `nef-licensing/CONTRIBUTING.md`。
10. **许可协议（License）与致谢（Acknowledgments）**：准确列出代码许可、文档许可、商标政策与示例代码声明。

**不应放入 README 的内容**：
- 文件头模板写法、注释写法规定、报错清单生成流程等维护者内部规范（应放入 `nef-licensing/CONTRIBUTING.md`）。
- 与 `Features` 重复的长段原理阐述。
- `text` 标记的命令行代码块（应标为 `powershell` / `bash` / `sh`）。

### 3.2 CHANGELOG（`CHANGELOG.md` / `CHANGELOG.zh-CN.md`）

目标读者是**升级版本或查阅历史变更的用户与贡献者**，遵循 [Keep a Changelog](https://keepachangelog.com/) 规范。

**标准结构**：

- 顶部说明文档用途、另一语言版本链接与版本号策略链接。
- 按版本号倒序排列：`## [vX.Y.Z] - YYYY-MM-DD`。
- 每个版本下只使用标准分组（有内容才写，不留空节）：
  - 英文：`Added` / `Changed` / `Deprecated` / `Removed` / `Fixed` / `Security`
  - 中文：`新增` / `变更` / `弃用` / `移除` / `修复` / `安全`
- 每条变更用 1–2 句写清**用户可感知的变化**（API 名称、行为变化、破坏性变更标注、错误码、修掉什么问题）。

**严禁写入 CHANGELOG 的内容**：

- 内部研发阶段与批次编号（如 `Phase 3`、`P0 七项`、`P1 四项`、`Fix-1`、`Opt-2`）。
- 内部审查过程与轮次流水账（如“第二轮交叉审查”“第三轮五路只读审查”“主代理亲看日志”）。
- 单次验收命令输出（如 `gofmt -l . 干净`、`go test 全 20 包通过`、`fuzz 短跑 3 秒`）。
- 内部实现计数流水账（如“关键字仍 35 个、运行期例程从 214 条到 218 条、状态块从 252,232 到 252,248 字节、报错原文从 394 句到 397 句”）。
- 同一版本开发期间引入又在发版前修掉的中间回归（外部用户从未见过该版本）。
- 本机环境偶发问题记录（如本机 DNS 劫持、沙箱清理受限）与发布产物字节数 / SHA-256 哈希（哈希应放在 Release 页面的 `SHA256SUMS.txt`）。

### 3.3 中英文双语同步规则

- 英文版为默认文件名（`README.md`、`CHANGELOG.md`），中文版使用 `.zh-CN.md` 后缀（`README.zh-CN.md`、`CHANGELOG.zh-CN.md`）。
- 两份文件在顶部互相链接，章节结构、版本号、API 名称与事实陈述逐项对应。
- 英文文档中不出现中文链接文字或中文混排句子（指向中文资源时使用英文说明并注明 `Chinese-only`）。
- 中文文档遵循中英文/数字间留半角空格、中文正文使用全角标点的排版规则（由 `zhlint` 校验）。

---

## 4. 提交前必检清单

每次修改公开文档后，依次执行以下检查：

1. **验证代码示例**：若改动了文档中的 Nef 代码，用根目录 `nf.exe` 实际运行并核对输出。
2. **公开文档引用检查**（防止引入本地私有路径或内部编号）：

   ```powershell
   cd compiler
   go test ./cmd/nf -run TestPublicDocsDoNotCiteLocalOnlyMaterial -count=1 -v
   ```

3. **中文排版检查**（校验 `README.zh-CN.md`、`CHANGELOG.zh-CN.md` 及站点中文页）：

   ```powershell
   cd site
   npm run typography
   ```

4. **站点完整校验**（若改动了 `site/` 下的文档）：

   ```powershell
   cd site
   npm run verify
   ```

5. **人工终审**：通读全文，删掉所有营销形容词、过渡垫话、自造词和未经核实的表述。
