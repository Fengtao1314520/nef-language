---
layout: home

title: Nef
titleTemplate: false
description: Nef 编译为机器码：无运行时依赖、无垃圾回收；类型与所有权在编译期确定。

hero:
  name: "Nef"
  text: "直接编译为机器码的静态类型语言"
  tagline: "不用建工程，不用写 main，一个文件就是一个程序。"
  actions:
    - theme: brand
      text: 语法一览
      link: /reference/034_syntax
    - theme: alt
      text: 从第一课开始
      link: /learn/022_start

features:
  - title: "<span class=\"key\">原生机器码</span>：编译为独立可执行文件"
    details: 不依赖运行时，也没有垃圾回收器，运行过程不会出现 GC 停顿。
  - title: "<span class=\"key\">显式类型</span>：读每一行都不必回查上文"
    details: 变量、参数、返回值与字段都需要显式标注类型。编译器不做类型推断，代码意图就写在原地。
  - title: "<span class=\"key\">编译期所有权</span>：无需手写生命周期标注"
    details: 可变值同一时刻只有一个持有者，字符串使用原子引用计数管理。双重释放和悬垂引用在编译期就会被排除。
  - title: "<span class=\"key\">精简内核</span>：35 个关键字、23 个运算符"
    details: 内建十五组标准库函数。计数循环只有一种写法，条件表达式只接受布尔值。
---

## 程序示例

在 Nef 中，一个 `.nf` 文件就是一个完整的程序。单个文件会从第一行顺序执行到最后一行，不需要定义 `main` 函数；如果拆分成多个文件，被引用的文件会先执行，入口文件最后执行（详见[多个文件](/reference/042_modules)）。

```nf
let items:list<string> = ["书包", "笔记本", "雨伞"]

method count_chars(words:list<string>):int {
    let total:int = 0
    for (w:string in words) {
        total = total + length(w)
    }
    return total
}

console.print("一共", count_chars(items), "个字")
```

```text
一共 7 个字
```

## 从哪里开始

| 页面 | 内容 |
| --- | --- |
| [入门指南](/learn/021_index) | 第一次写 Nef？从十一课循序渐进的教程开始，每课都附有可运行的示例 |
| [语法参考](/reference/033_index) | 查阅词法单元、关键字、类型大小与编译期规则 |
| [标准库](/stdlib/044_index) | 按组查阅十五组内建函数的签名、返回值与用法 |
| [库](/libs/062_web_test) | 用 Nef 编写的外部库：浏览器驱动层与用例运行层 |
| [工具与调试](/tools/059_cli) | 命令行用法、报错原文索引、编辑器插件与断点调试 |
| [关于](/about/064_design) | 了解核心设计取舍、实测数据、版本兼容性与许可范围 |
