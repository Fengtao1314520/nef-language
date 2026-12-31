# Nef

面向 Windows x64 的静态类型编译型语言：编译期所有权管理、无垃圾回收、直接生成独立本机可执行文件。

[![代码许可](https://img.shields.io/badge/license-Apache--2.0%20%E4%B8%8E%20Nef%20Output%20Exception-green)](LICENSE)
[![文档许可](https://img.shields.io/badge/docs-CC%20BY%204.0-yellow)](nef-licensing/LICENSE-DOCS.md)
[![平台](https://img.shields.io/badge/platform-Windows%20x64-lightgrey)](#环境要求)

[官网与文档](https://fengtao1314520.github.io/nef-language/) · [更新记录](CHANGELOG.zh-CN.md) · [English](README.md)

## 示例

```nf
method sum(xs:list<int>):int {
    let total:int = 0
    for (x:int in xs) {
        total = total + x
    }
    return total
}

let name:string = "Nef"
let nums:list<int> = [1, 2, 3, 4]
console.print("hello, " + name + "; sum = " + number.to_string(sum(nums)))
```

保存为 `hello.nf` 后运行：

```powershell
.\nf.exe hello.nf
# hello, Nef; sum = 10
```

向 `sum` 传入 `nums` 得到的是只读借用，`nums` 在调用处仍保持有效。读取容器槽位（如 `nums[0]`）同样返回只读借用，不能直接赋给变量、写入字段或作为返回值；若要取出元素并转移所有权，使用 `list.remove_at(index)`、`dict.take(key)` 或 `json.take(key)`。文本不可变，多个句柄共享同一份底层数据。

## 特性

- **编译期所有权，无垃圾回收**：所有权由位置决定。赋给变量、写入字段或容器槽位、装箱或 `return` 会转移所有权；读取位置或传参得到只读借用。释放点在编译期确定，于最后持有者的作用域结束时按声明逆序执行。
- **直接生成 x86-64 机器码**：编译器使用 Go 编写，零第三方依赖，直接输出独立的 Windows PE 可执行文件。产物仅调用操作系统库（`kernel32`、`ws2_32`、`winhttp`），不需要单独安装运行时，也不链接 C 运行时。
- **一套编译链，两种运行方式**：`nf 文件.nf` 在内存中编译并直接执行，不生成中间文件；`nf build 文件.nf` 输出独立的 `.exe`。两者使用相同的静态检查与机器码生成逻辑。
- **单态化泛型与单接口约束**：`class`、`struct`、`enum`、顶层函数与方法均支持类型参数及单接口约束（`class Bucket<Item>`、`method show<T:Printable>(item:T)`）。受约束泛型体在声明处即可提前检查并获得 LSP 成员补全，每个具体实例单态化为独立代码与内存布局，运行期不存在类型参数。
- **值传递线程模型**：`thread.start(函数, 值)` 在新线程中执行函数并返回 `Thread<T>`，`wait()` 等待结束并取回返回值。单次移交之外，多次收发使用有界通道 `Channel<T>`，用户代码不需要手动加锁。
- **标准库与工具链**：内置十六组标准库（文本、容器、文件、时间、数学、JSON、正则、TCP/HTTP、子进程、线程、通道），支持源码包分发（`.nfpack`），附带格式化工具（`nf fmt`）、语言服务器（`nf lsp`）、调试适配器（`nf dap`）和 VS Code 插件。

## 快速开始

### 1。 获取 `nf.exe`

- **预编译包**：从 GitHub Releases 页面下载 `nf.exe` 与 VS Code 插件包（`.vsix`）。
- **从源码构建**（需要 Windows x64 与 Go 1.27 及以上版本）：

```powershell
cd compiler
go build -trimpath -o ..\nf.exe .\cmd\nf
```

`.\nf.exe version` 会输出版本号与目标平台（本地构建默认为 `nf dev windows-x64`）。若需注入发版版本号，可在上述命令后追加 `-ldflags "-X main.version=vX.Y.Z"`。

### 2。 运行或编译程序

```powershell
.\nf.exe samples\shapes.nf
.\nf.exe build samples\stock.nf -o stock.exe
.\stock.exe
```

## 命令行参考

| 命令 | 说明 |
| --- | --- |
| `nf 文件.nf [参数…]` | 在内存中编译并直接运行，不生成中间文件 |
| `nf build 文件.nf [-o 产物.exe] [--no-cache]` | 编译生成独立的 Windows x64 可执行文件，`--no-cache` 跳过增量缓存 |
| `nf clean [目录]` | 清理工程目录下的增量编译缓存 `.nf-cache/` |
| `nf pack 门面.nf [-o 包.nfpack]` | 将包的源码打包为 `.nfpack` 文件 |
| `nf inspect 包.nfpack` | 只读审计包的元数据、依赖树与条目校验状态，不解压也不写盘 |
| `nf check 文件.nf [--format json] [--lint]` | 执行词法、语法与静态检查，报错附带文件名、行号与列号 |
| `nf test [路径…] [--filter 关键词] [--offline\|--external-only] [--leak-check] [--leak-rounds 轮数] [--format text\|json] [--timeout 毫秒]` | 发现并在内存中直跑 `.nf` 测试文件，支持用例筛选、分组与三点资源泄漏检查 |
| `nf api [--format json] <文件.nf\|目录>` / `nf api diff <旧> <新>` | 导出公共 API 签名（含 `take`、带数据枚举、单接口约束）或对比破坏性变更 |
| `nf schema <文件.nf\|目录> [类型名]` | 编译期导出 Draft 2020-12 JSON Schema |
| `nf explain [--symbol 名字] [--line 行号] <文件.nf\|目录>` | 解释对象的创建、`take` 移交、借用表剪枝与失效原因 |
| `nf doc [--format json] <文件.md\|目录>…` | 静态检查 Markdown 文档中的 `nf`/`nf-bad` 代码示例 |
| `nf lock [目录] [--check]` | 生成或校验 `nf.lock.json` 依赖 SHA-256 锁文件 |
| `nf tokens 文件.nf` | 输出记号流（每行一个 `类型:文字`） |
| `nf ir 文件.nf` | 输出降级后的中间码，不生成机器码 |
| `nf fmt 文件.nf [-w]` | 按编辑器规则格式化源码；默认输出到标准输出，`-w` 原地写回 |
| `nf lsp` | 通过标准输入输出运行的语言服务器，检查规则与 `nf check` 一致 |
| `nf dap` | 供 VS Code 使用的调试适配器（断点、单步、调用栈、变量、`breakOnThrow`） |
| `nf version` | 输出编译器版本与平台，退出码恒为 0 |

## 环境要求

- **目标平台**：仅支持 Windows x64。生成的 PE 仅导入 `kernel32`、`ws2_32` 与 `winhttp`，目前无跨平台层。
- **构建编译器**：Go 1.27 或更新版本（测试环境为 `go1.27.1 windows/amd64`）。
- **构建文档站与 VS Code 插件**：Node.js 与 npm。

## 仓库结构

| 路径 | 内容 |
| --- | --- |
| `compiler/` | 工具链 Go 源码（单模块，零第三方依赖） |
| `samples/` | 十份示例程序，每份对应一条端到端测试 |
| `webtest/` | 使用 Nef 编写的浏览器自动化测试库与运行层 |
| `site/` | 文档网站（VitePress）及自动检查脚本 |
| `vscode/` | VS Code 插件（语法高亮、诊断、补全、悬停说明、跳转定义、查找引用、重命名、格式化、F5 调试） |
| `.github/workflows/` | 文档站发布与模糊测试的 GitHub Actions 工作流 |
| `nef-licensing/` | CLA、商标政策、贡献指南、文档许可与文件头模板 |
| `CHANGELOG.md` / `CHANGELOG.zh-CN.md` | 各版本变更记录（中英文） |

## 测试

运行编译器与端到端测试套件：

```powershell
cd compiler
go test ./...
```

该套件覆盖语言规则、降级中间码、编译器报错文本以及 `samples/` 中全部示例的端到端运行比对。

运行文档站校验套件：

```powershell
cd site
npm run verify
```

校验脚本会编译站点中的每一段 `nf` 代码、核对错误写法示例是否以精确的编译器报错拦截，并实际运行示例以比对输出。

## 文档与参与贡献

- **文档**：在线文档见 [Nef](https://fengtao1314520.github.io/nef-language/)（源码位于 [site/](site/)）；版本号含义与 `1.x` 兼容承诺见[版本与兼容](site/about/066_versions.md)；每版变更见 [CHANGELOG.zh-CN.md](CHANGELOG.zh-CN.md)。
- **参与贡献**：提交 Pull Request 前请阅读 [nef-licensing/CONTRIBUTING.md](nef-licensing/CONTRIBUTING.md) 与[贡献者许可协议](nef-licensing/CONTRIBUTOR_LICENSE_AGREEMENT.md)。
  - 编译器报错原文属于公开接口：测试与文档只记录实际运行输出的原话，不凭记忆编写。
  - 自动检查失败时，不得为通过检查而修改期望值。只有语言规则变更才能修改期望值，且须先更新站点中的语言规则文档。

## 许可协议

- **代码**（编译器、工具链、运行时、标准库、VS Code 插件）：Apache License 2.0 附带 **Nef Output Exception**，`nf` 生成的机器码不受任何传染性条款约束。详见 [LICENSE](LICENSE)、[LICENSE-EXCEPTION](LICENSE-EXCEPTION) 与 [NOTICE](NOTICE)。
- **文档与网站正文**：[CC BY 4.0](nef-licensing/LICENSE-DOCS.md)。`site/tools-site/` 与 `site/.vitepress/` 中的脚本属于代码，遵循上一条许可。
- **商标**：语言名称 `Nef` 受 [nef-licensing/TRADEMARK_POLICY.md](nef-licensing/TRADEMARK_POLICY.md) 约束。
- **示例与文档代码片段**：`samples/` 下的示例程序以及本 README 与文档站点正文中的代码不受许可证限制，可按任意条款使用且无需署名（见 [NOTICE](NOTICE)）。

## 致谢

编译器、标准库、文档网站、VS Code 插件和本 README 均使用 opencode、deepseek、workbuddy 开发完成。语言设计、架构与每一次合并决策均由作者本人决定。
