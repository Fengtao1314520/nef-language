# 用例运行层 test_run

`test_run` 构建在 `web_test` 之上，负责将浏览器操作组织成用例组、用例和步骤，并生成终端输出与报告文件。它只对外导出一个类型 `Run`。

该库同样用 Nef 编写，仅包含单个文件；运行一份用例文件就对应一次独立的程序执行。

## 安装方式

由于 `test_run` 依赖 `web_test`，你需要将两个包一并放入工程的 `libs/` 目录。具体放置方法与打包命令见[浏览器驱动库 web_test](/libs/062_web_test) 的“安装方式”一节。

## 用例文件的写法

每份文件对应一个用例组。组名传给 `group_begin` 的第一个参数，各条用例通过 `switch` 分支组织，标题则存放在 `list<string>` 中按索引对应。

```nef
import wt from "libs/web_test"
import tr from "libs/test_run"

let titles:list<string> = ["填对了就进得去", "错密码进不去"]
let run:tr.Run = tr.begin_run(exe, profile, out_dir)
let page:wt.Page = null

method before_each(which:int) {
    run.step("确认这一页已经打开")
    page.expect_title("登录")
}

method after_each(which:int) {
    run.step("清掉那句提示")
    page.find_element_by_css("#tip").write_text("")
}

method one_case(which:int) {
    switch (which) {
        0 {
            run.step("填上用户名")
            page.find_element_by_css("#name").write_text("nef")
            run.step("点登录")
            page.find_element_by_css("#submit").click()
            page.expect_text_css("#tip", "欢迎, nef")
        }
        1 {
            run.step("填上不对的密码")
            page.find_element_by_css("#pass").write_text("wrong")
            page.expect_text_css("#tip", "用户名或密码不对")
        }
    }
}

method group_login() {
    let home:int = run.group_begin("表单登录", start_url)
    for (i:int from 0 until length(titles)) {
        if (!run.picked(titles[i])) {
            continue
        }
        page = wt.page_at(run.case_begin(titles[i]))
        try {
            before_each(i)
            one_case(i)
            run.case_pass()
        } catch (code, msg, at) {
            run.case_fail(code, msg)
        }
        after_each(i)
        run.case_end()
    }
    run.group_end()
}

run.pick([])
group_login()
run.finish()
```

在上面的骨架中，`exe`、`profile`、`out_dir` 和 `start_url` 通常从命令行 `args` 读取并赋给顶层 `let` 变量。你可以参考仓库中的 `webtest/cases/login.nf` 查看完整用例。

编写时需要注意以下三点调用顺序：

- `run.pick(...)` 必须在所有分组函数之前调用，用于登记要运行的用例标题；循环内通过 `picked(title)` 逐条筛选。
- 每条用例的第一次 `case_fail` 会锁定失败结果，后续调用 `case_pass` 不会覆盖它；再次调用 `case_fail` 仅会在失败信息下方追加说明。
- `case_end()` 负责输出本条用例结果、写入报告并关闭对应标签页。如果遗漏调用，该用例会停留在未上报状态，并在收尾时被记为失败。

## 成员

| 写法 | 返回 | 作用 |
| --- | --- | --- |
| `tr.begin_run(exe, profile, dir)` | `Run` | 启动浏览器，清空并重建输出目录，返回 `Run` 实例 |
| `run.pick(names)` | 没有 | 登记待运行的用例标题列表；传入空列表表示运行全部 |
| `run.picked(title)` | `boolean` | 判断该标题是否被选中，供循环中的 `if` 调用 |
| `run.group_begin(name, url)` | `int` | 用例组开场操作：打开起始页面并返回页号 |
| `run.group_end()` | 没有 | 关闭 `group_begin` 打开的页面 |
| `run.case_begin(title)` | `int` | 开始一条用例：新开标签页并返回页号，你可通过 `wt.page_at(index)` 获取页面句柄 |
| `run.step(label)` | 没有 | 记录一个步骤，以及它距离用例开始的耗时（毫秒） |
| `run.case_pass()` | 没有 | 标记当前用例通过 |
| `run.case_fail(bad_code, bad_msg)` | 没有 | 标记当前用例失败，并立即采集截图与整页文本 |
| `run.case_end()` | 没有 | 结束当前用例：打印结果、写入报告并关闭标签页 |
| `run.skip(title, reason)` | 没有 | 在报告中记录一条“跳过”结果及原因 |
| `run.finish()` | 没有 | 打印汇总并写出终端报告文本，关闭浏览器；若存在失败用例则以退出码 `1` 结束 |

`case_begin` 之所以返回页号而不是 `Page`，是因为包门面只能导出本包定义的类型：`test_run` 的字段与方法签名都不能出现 `web_test` 的类型。因此在脚本中需要通过 `wt.page_at(index)` 将页号转换为句柄。

## 步骤与失败时留下的记录

`run.step(label)` 记录的步骤只在用例失败时打印；通过的用例仅输出一行结果。调用 `case_fail` 时，框架会自动向浏览器获取一张 PNG 截图和整页可见文本，并以当前用例序号命名写入输出目录（例如 `case-3.png` 与 `case-3.txt`），你无需在脚本中手动编写采集逻辑。

失败用例在终端上会展开显示步骤列表、错误说明与快照路径：

```text
  x 等那块后出来的  25 毫秒
      - 每条用例开头先确认这一页已经打开
      - 等那块 400 毫秒后才出来的方块
      ! 等不到元素：按CSS「#arrived」等了 20 毫秒（205）
      图 /临时/out/case-4.png  页面 /临时/out/case-4.txt
```

## 报告

每次运行开始时，框架都会先清空输出目录，再写入以下三类文件：

| 文件 | 内容 |
| --- | --- |
| `report.jsonl` | 每条用例一行 JSON，便于脚本解析 |
| `report.txt` | 与终端输出一致的纯文本报告 |
| `case-<序号>.png`、`case-<序号>.txt` | 仅失败用例生成，保存失败瞬间的截图与整页文本 |

`report.jsonl` 的每行包含九个字段：`group`、`case`、`state`、`ms`、`code`、`msg`、`shot`、`text` 和 `steps`。其中 `state` 取值为 `pass`、`fail` 或 `skip`，`ms` 为耗时毫秒数；`code` 与 `msg` 仅在失败时非零或非空；`shot` 与 `text` 记录附件路径；`steps` 以分号分隔各步骤。对于跳过的用例，`ms` 与 `code` 均为 `0`，`msg` 保存跳过原因。

在终端报告中，每行前缀使用 `ok`（通过）、`x`（失败）或 `--`（跳过）标识状态，并在末尾输出统计汇总：

```text
→ 5 条：通过 3，失败 1，跳过 1
报告 /临时/out/report.jsonl
```

## 一次运行一组

单个用例文件可以直接通过 `nf 用例文件.nf` 运行。如果要批量执行一组用例，可以使用 `webtest/run_all.nf` 遍历目录，逐个启动 `nf.exe` 进程运行，并合并所有 `report.jsonl` 结果：

```text
./nf.exe webtest/run_all.nf "C:/Program Files/Google/Chrome/Application/chrome.exe" <仓库目录>/webtest/cases <一处空的目录>
```

你还可以在末尾追加两个可选参数：`nf.exe` 的路径，以及需要执行的用例文件名列表（不含 `.nf` 后缀，以逗号分隔）。需要注意，命令行中的两个目录都必须填写绝对路径，因为用例脚本中的 `file:///` 地址基于 `cases` 目录的上一级拼接，浏览器不接受相对路径。

运行时，每份用例都会分配独立的浏览器 profile 目录（`输出目录/profiles/<文件名>`），避免相互干扰。合并后的报告保存为 `all.jsonl` 与 `all.txt`：工具会在每条记录开头插入 `"file"` 字段标明来源文件，并在末尾追加汇总行，不会改动原始记录。退出码为 `0` 表示全部通过，`1` 表示存在失败用例，`2` 表示运行异常（例如目录不存在或某份用例未生成报告）。

## 未提供的能力

- 框架未内置自动重试，如需重试请在脚本循环中自行实现。
- 暂不支持并发执行：所有用例共享同一个浏览器和报告输出，串行执行可以确保顺序稳定并准确定位失败现场（虽然语言支持[线程](/stdlib/067_thread)，但本层不会自动创建线程）。
- 不支持传入回调函数，生命周期钩子在循环中显式调用。
- 报告仅支持终端文本与 `report.jsonl` 两种格式，不生成 HTML 报告，也不向外部服务上报结果。

## 参见

- [浏览器驱动库 web_test](/libs/062_web_test)：用例运行层的底层依赖
- [多个文件](/reference/042_modules)：`libs/` 目录与 `.nfpack` 容器规则
- [错误处理](/learn/031_errors)：`try` 与 `catch` 的用法
