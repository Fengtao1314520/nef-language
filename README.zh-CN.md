# Nef

![版本](https://img.shields.io/badge/version-v1.0.0-blue)
[![代码许可](https://img.shields.io/badge/license-Apache--2.0%20%E4%B8%8E%20Nef%20Output%20Exception-green)](LICENSE)
[![文档许可](https://img.shields.io/badge/docs-CC%20BY%204.0-yellow)](nef-licensing/LICENSE-DOCS.md)
[![平台](https://img.shields.io/badge/platform-Windows%20x64-lightgrey)](#依赖)

English version: [README.md](README.md).

Nef 是一门静态类型语言：类型必须显式标注，没有垃圾回收。

所有权由位置决定。把一份可变的数据交出——赋给一个名字、写进字段或容器的一个位置、装箱、`return`——所有权随之转移；读一个位置、传一个参数，得到的是只读借用，源位置不受影响。文本是例外：它不可变，多个句柄共用同一块。

释放点由编译器在编译期确定：最后一个持有者的作用域结束时释放，顺序与声明相反。编译器用 Go 写成，直接生成 x86-64 机器码，产物是一个独立的 `.exe`。

编译后的程序只依赖操作系统提供的几项能力：标准输出、内存、进程退出，以及套接字和 HTTP 用到的系统库。不需要运行时，不需要安装任何组件，也不链接 C 运行时。

## 概览

- [特点](#特点)
- [依赖](#依赖)
- [构建](#构建)
- [第一个程序](#第一个程序)
- [命令行](#命令行)
- [测试](#测试)
- [目录](#目录)
- [参与贡献](#参与贡献)
- [许可](#许可)
- [致谢](#致谢)

## 特点

- 传参和读位置得到的都是只读借用；所有权只在交出时转移——赋给一个名字、写进字段或容器的一个位置、装箱、`return`。文本不复制，多个句柄共用同一块。释放顺序与声明相反，在编译期确定。
- 泛型：`class`、`struct`、顶层函数和方法都能带类型参数（`class Basket<Item>`）。程序用到哪个实例，该实例就单态化成独立的代码与形状；类型参数在运行期不存在。
- 线程：`thread.start(函数, 值)` 在新线程上运行函数，返回 `Thread<T>` 句柄，`wait()` 等待结束并取回结果。没有锁，没有条件变量，两条线程之间只有一个值进去、一个值出来。
- 检查与机器码只有一份，运行方式有两条：`nf 文件.nf` 在内存里编译后直接执行，`nf build` 生成独立的可执行文件。
- 标准库十五组：文本、容器、文件、时间、数学、JSON、正则、网络（TCP 与 HTTP）、子进程、线程。
- 包以源码形式分发（`.nfpack`），由使用它的项目重新编译。
- VS Code 插件：语法高亮、编译期报错、补全、悬停说明、跳转到定义、查找引用、重命名、格式化文档，按 F5 直接调试；底层是 `nf lsp` 与 `nf dap`。
- `webtest/` 是用 Nef 写的浏览器自动化测试库，也是这门语言的第一份外部库。

## 依赖

- Windows x64，编译器和产物只支持这一个平台。生成的 PE 只引用 `kernel32`、`ws2_32` 和 `winhttp`，目前没有跨平台层。
- 构建编译器需要 Go 1.27 或更新；测试环境为 `go version go1.27.1 windows/amd64`。
- 构建网站和 VS Code 插件需要 Node.js 和 npm。

## 构建

```text
cd compiler
go build -trimpath -o ../nf.exe ./cmd/nf
```

`nf.exe` 生成在仓库根目录，运行示例使用的就是它。`./nf.exe version` 打印版本号和目标平台；未注入版本号时输出 `nf dev windows-x64`。需要带版本号的产物，在上面的命令后追加 `-ldflags "-X main.version=vX.Y.Z"`。

每个发布版的 `nf.exe` 和 VS Code 扩展包都发布在该版本的 GitHub Releases 页面上。版本号各位何时变化、`1.x` 承诺什么，见网站上的[版本与兼容](site/about/066_versions.md)；每一版的改动记录在 [CHANGELOG.md](CHANGELOG.md)。

可以直接运行示例，也可以把它编译成可执行文件：

```text
./nf.exe samples/shapes.nf
./nf.exe build samples/stock.nf -o stock.exe
./stock.exe
```

## 第一个程序

```nf
let name:string = "Nef"
let xs:list<int> = [1, 2, 3]
let total:int = 0
for (x:int in xs) {
    total = total + x
}
console.print("hello, " + name + "; sum = " + number.to_string(total))
```

保存为 `hello.nf` 后运行 `./nf.exe hello.nf`。类型标注属于声明的一部分；`total = total + x` 只是为一个 `int` 重新赋值。

读 `xs[0]` 得到的是只读借用，读取不影响该位置的内容，因此借用不能赋给一个名字、写进字段或另一个容器的位置，也不能 `return`。文本不同：多个句柄共用同一块，所以 `let s:string = xs[0]` 合法。要把元素取出由自己持有，使用 `xs.remove_at(0)`；字典用 `d.take(key)`，JSON 树用 `tree.take(key)`。

## 命令行

| 命令 | 作用 |
| --- | --- |
| `nf 文件.nf [参数…]` | 在内存里编译后直接执行，不生成中间文件 |
| `nf build 文件.nf [-o 产物.exe]` | 生成独立的可执行文件 |
| `nf pack 门面.nf [-o 包.nfpack]` | 把一个包的源码装进 `.nfpack`，供其他项目使用 |
| `nf inspect 包.nfpack` | 只读审计一份包：元数据、依赖树、各条目的校验状态。不解压，不写磁盘 |
| `nf check 文件.nf` | 词法、语法、静态检查依次执行，报错附带文件名、行号与列号 |
| `nf tokens 文件.nf` | 输出记号流，每行一个 `类型:文字`；站点的语法高亮以它为准 |
| `nf ir 文件.nf` | 输出降级后的中间码，不生成机器码，也不写文件 |
| `nf fmt 文件.nf [-w]` | 按编辑器"格式化文档"的规则排版；默认输出到标准输出，`-w` 原地写回 |
| `nf lsp` | 语言服务器，从标准输入读取编辑器的协议消息；检查规则与 `nf check` 相同 |
| `nf dap` | 调试适配器：断点、单步、调用栈、变量，以及停在未被捕获的抛出上（`breakOnThrow`）。VS Code 中按 F5 使用的就是它 |
| `nf version` | 打印编译器版本后退出，退出码恒为 0，便于脚本判断是否安装 |

## 测试

```text
cd compiler
go test ./...
```

测试既检查语言规则与降级后的中间码，也实际运行程序。`samples/` 中每份示例都有一条端到端测试，其中几份会编译出产物，作为子进程启动，再逐行比对输出。

编译器对用户输出的每一句报错原文都记录在 `compiler/testdata/报错文字.txt`，测试从源码中抄出并逐句比对。修改句子后没有重新生成这份列表，测试就会失败。

`compiler/` 下每个 `.go` 文件开头都带有 `nef-licensing/templates/FILE_HEADER.txt` 中的 Apache-2.0 许可声明。

注释只写这段代码做什么、为什么这样做、什么情况下不成立，不引用语言规则的章节号、决定编号，也不引用公开目录中不存在的文档名。

网站另有自动检查（在 `site/` 中运行 `npm run verify`）：每段 `nf` 示例都必须能编译通过；标为错误写法的每段都必须被拦截，且报错文本与编译器输出整行相等；凡标明输出的段落，都实际运行后再比对。

## 目录

| 位置 | 内容 |
| --- | --- |
| `compiler/` | 整套工具链的 Go 源码：一个模块，零第三方依赖 |
| `samples/` | 十份示例程序，每份同时是一条端到端测试的用例 |
| `webtest/` | 用 Nef 写的浏览器自动化测试库与脚本运行层 |
| `site/` | 文档网站（VitePress）及其七项检查 |
| `vscode/` | VS Code 插件 |
| `.github/workflows/` | 构建并发布文档网站的 GitHub Pages 工作流 |
| `nef-licensing/` | 其余许可文本：CLA、商标政策、贡献流程、文档许可、Apache 原文、文件头与例外模板 |
| `CHANGELOG.md` | 每一版的改动记录 |

## 参与贡献

先读 [nef-licensing/CONTRIBUTING.md](nef-licensing/CONTRIBUTING.md) 和旁边的贡献者许可协议。在本仓库中修改需要遵守两条规则：

- 编译器报错原文是接口的一部分。测试和文档中记录的都是实际运行得到的原话，不凭记忆编写。
- 自动检查失败时，不得为了让检查通过而修改期望值。只有语言规则本身发生变化才能修改期望值，并且必须先把这条规则写进网站上的语言规则：改的是语言，不是测试。

## 许可

- 代码（编译器、工具链、运行期、标准库、插件）：Apache License 2.0，另附 **Nef Output Exception**，`nf` 生成的机器码不受任何传染性条款约束。全文见 [LICENSE](LICENSE)，例外条款见 [LICENSE-EXCEPTION](LICENSE-EXCEPTION)，第三方署名见 [NOTICE](NOTICE)；这三份文件随 VS Code 扩展包一起分发。
- 文档与网站文字：[CC BY 4.0](site/LICENSE)。`site/tools-site/` 和 `site/.vitepress/` 中的脚本属于代码，遵循上一条。
- 语言名称 `Nef` 受[商标政策](nef-licensing/TRADEMARK_POLICY.md)约束。
- `samples/` 下的十份示例程序，以及这份 README 和网站正文中出现的代码，不受任何许可证约束：可以按任意条款用于自己的程序，无需署名。该声明出自 [NOTICE](NOTICE) 中许可摘要的最后一条。

## 致谢

编译器、标准库、网站、VS Code 插件和这份文档均使用 opencode、deepseek、workbuddy 开发完成。语言设计、架构，以及每一次合并的取舍，由作者本人决定。
