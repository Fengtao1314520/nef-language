# 多个文件

Nef 程序可以拆分为多个 `.nf` 文件：命令行指定的文件作为入口文件，其余文件通过 `import` 引入。

## import

```nf
// util.nf
export method helper(n:int):int { return n * 2 }

method only_here():int { return 1 }      // 别的文件 import 了也拿不到
```

```nf
// main.nf
import { helper } from "./util.nf"

console.print(helper(3))   // 6
```

| 项目 | 规则 |
| --- | --- |
| 语法形式 | 工程内文件之间仅支持具名导入：`import { ... } from "相对路径"`。不支持 `import * as`、无绑定导入 `import "./x.nf"` 或 `export default`。引入 `.nfpack` 包使用另一种语法，见下文[包](#包) |
| 路径解析 | 必须包含 `.nf` 后缀。推荐以 `./` 或 `../` 开头，按**当前源文件**所在目录解析；省略前缀时按执行命令的当前工作目录解析，易因切换目录导致找不到文件 |
| 路径分隔符 | 统一使用 `/`，Windows 下同样如此（`\` 在字符串中为转义符） |
| 大小写敏感 | 编译器不校验路径大小写，直接交由文件系统打开。在不区分大小写的系统上可能正常通过，但迁移到区分大小写的系统时必须与真实文件名完全一致 |
| 导出检查 | 花括号内的每个标识符都必须在目标文件中通过 `export` 导出；引入未导出标识符或路径不存在均触发编译错误 |
| 重命名 | 支持 `import { helper as h } from "./util.nf"`，此后本文件内仅使用 `h` |
| 重复引用 | 同一文件被多条路径引入时仅执行一次 |
| 循环引用 | 禁止循环 `import`，编译期报错；可将公共部分提取到第三个文件 |
| 未使用检查 | 导入的标识符若在本文件中未被使用会触发编译错误（标准库十六个组名不参与此检查） |

同一工程内的所有文件共享全局命名空间：不同文件中若出现同名定义，会触发编译错误（如 `'Pair' is already defined` 或 `redefinition of function 'make'`）；`import ... as` 仅修改本地别名，无法解决定义处重名。

命名空间隔离仅在**包**（`.nfpack`）之间生效，不同包可以各自包含同名类型（如 `Pair`）。

## export

仅使用 `export` 修饰的定义对外可见；支持导出的六种定义为 `method`、`struct`、`class`、`interface`、`enum` 和 `const`（以及 `type` 别名）。

顶层 `let` 变量不能使用 `export` 导出，它仅在本文件内可见；`export const` 导出的是不可变常量，外部引入后只能读取。旧代码中跨文件共享可变状态曾使用 `export shared`（已废弃，见下文）。

```nf-bad
export let count:int = 0     // 报：cannot export top-level 'let'; use 'export shared' for shared mutable state
```

## 顶层执行顺序

每个文件的顶层语句都会执行一次：被引入的文件先于引入它的文件执行，入口文件最后执行；被多处引入的同一文件仍只执行一次。由于禁止循环依赖，初始化顺序总是确定的。

顶层同样构成一个作用域，支持 `let` 与 `const` 声明，但顶层声明的值**在程序整体执行结束时**按声明反序释放，而非本文件末尾释放。具体释放顺序与原因见[值与存放](/reference/038_memory)。

`args` 是仅在入口文件顶层预置的标识符，其他文件中引用 `args` 会触发编译错误；如需在其他文件使用命令行参数，请由入口文件显式传参。将 `args` 传入 `console.print(args)`、`length(args)` 或自定义借用参数时均为只读借用，不会使 `args` 失效。

## 顶层定义顺序

同一文件内的顶层定义（包括 `import` 引入的标识符）不区分声明先后。编译器会先收集全部顶层标识符，再进行检查与调用解析；但入口文件中的顶层执行语句仍按源码顺序依次执行。

## 标准库免导入

以下十六个标准库组名在任何文件中均可直接使用，无需 `import`，也不能 `export`：`console`、`text`、`number`、`math`、`time`、`file`、`path`、`environment`、`regular_expression`、`json`、`bytes`、`net`、`http`、`process`、`thread`、`channel`。

## export shared（已废弃）

> **废弃提示**：`export shared` 当前仅作兼容保留，编译器会输出废弃警告，后续版本将不再支持。常量请改用 `export const`（支持值类型与 `string`），可变状态建议通过参数或对象显式传递。

旧代码可使用 `export shared` 声明跨文件共享的可变值：

```nf
// registry.nf
export shared bag:list<string> = []

export method note(entry:string) {
    bag.add(take entry)
}
```

```nf
// main.nf
import { bag, note } from "./registry.nf"

note("书包")
console.print(length(bag), bag[0])   // 1 书包
```

| 项目 | 规则 |
| --- | --- |
| 语法形式 | `export shared` 必须成对出现且仅限文件顶层；单独书写 `shared` 会触发编译错误 |
| 生命周期 | 不参与释放，随所属文件顶层初始化一次并存活至进程结束 |
| 移交限制 | 不允许移交或借用传参：`eat(bag)`、`let x = bag`、`return bag`、`box.add(take bag)`、`bag as object` 均触发编译错误，只能就地读写 |
| 容器元素 | 仍遵循单一持有者规则：读取 `bag[0]` 不移走元素；`string` 元素可直接赋值共享，独占引用元素须通过 `remove_at` 取出 |

为兼容旧代码，`export shared` 仍支持值类型、`string`、`enum`、`class` 及三种容器，但新代码应避免使用。

## 包

使用 `nf pack greet.nf -o libs/greet.nfpack` 可将一组源文件打包为 `.nfpack` 文件。使用方将其放入工程的 `libs/` 目录后即可离线引入，无需中央仓库（打包细节见[命令行工具](/tools/059_cli)）。

```text
import greet from "libs/greet"

let p:greet.Pair = greet.make()
console.print(p.left, greet.twice(21))
```

引入包时，整个包被绑定到一个自定义标识符上，成员访问统一写作 `包名.成员`。该标识符不得与本文件已有标识符重名，也不能占用十六个标准库组名。包内部同样通过 `import shout from "libs/shout"` 引用其依赖；打包时依赖已内嵌至包文件中，使用方无需重复安装。

包内只有通过 `export` 导出的成员对外可见；包对外的入口文件称为门面文件，按约定命名为 `<包名>.nf`。

| 项目 | 规则 |
| --- | --- |
| 版本匹配 | 版本号在 `nf.json` 中精确指定，不支持版本范围或自动选型；工程的 `nf.json` 与包文件版本不匹配时触发编译错误 |
| 作用域隔离 | 具名导入（花括号写法）不能引入包内文件；包内也无法访问宿主工程的标识符 |
| 同名包并存 | 允许两个包各自定义同名类型（如 `Pair`），也允许同一包的不同版本分别被不同依赖引入；不同包中的类型相互独立，不可混用 |
| 导出类型约束 | 门面导出的参数、返回值、字段及别名中，只能出现本包定义的类型，不得暴露内部依赖包的类型 |

## `nf.json` 字段

工程根目录与包均使用 `nf.json` 文件，但读取的字段略有不同：

| 字段 | 说明 | 工程根目录 | 包内 |
| --- | --- | --- | --- |
| `name` | 包名 | 可选 | 必填，须与门面文件名一致 |
| `version` | 版本号 | 可选 | 必填 |
| `entry` | 工程入口 `.nf` 文件路径 | 供 `nf check .` / `build .` / `run .` 读取（默认 `main.nf`） | 不读取 |
| `test_dir` | 工程测试目录路径 | 供 `nf test .` 自动发现测试文件 | 不读取 |
| `compiler` | 编译器版本约束（如 `>=1.0.0`、`^1.0.0`） | 编译与运行前校验 | 可选校验 |
| `deps` | 依赖包名及精确版本号 | 直接依赖的包版本 | 本包直接依赖的包版本 |
| `files` | 源文件的校验信息 | 不填写 | 由 `nf pack` 自动写入（含文件名、字节数与 SHA-256） |

如果工程根目录存在 `nf.lock.json`（由 `nf lock` 生成），加载包时还会自动校验依赖内容的 SHA-256 哈希，防止同版本号源码被篡改。依赖被嵌入包文件后，其所在目录（`pkg/依赖名/版本/nf.json`）也会保留各自的 `nf.json`。

`files` 字段由 `nf pack` 自动生成。导入包时编译器会逐项校验文件清单：内容被修改、存在未登记文件或缺失已登记文件均会报错并输出期望值与实际值。

由于 `files` 无法包含所在 `nf.json` 自身的校验值，如需验证整个 `.nfpack` 包的完整性，请比对包文件本身的哈希值。缺少 `files` 字段的旧版包文件在加载时会报错，重新执行 `nf pack` 即可。

`deps` 中的版本号必须是精确字符串（例如 `"2.0"`）；若实际包版本为 `"1.4"`，编译器会直接报错而不会自动替换。

## 命令

多文件工程下，命令行仅需指定**入口文件**：`nf hello.nf 甲 乙`（编译后直接运行）、`nf build hello.nf [-o tool.exe]`（生成独立可执行产物）和 `nf check hello.nf`（仅执行前端检查并报告文件、行号与列号）。其余文件通过 `import` 自动解析，无需逐个列出。完整的子命令列表与退出码见[命令行工具](/tools/059_cli)。

编译生成的产物可直接运行，目标机器无需安装 `nf` 或额外运行时环境。
