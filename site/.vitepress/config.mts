import { defineConfig } from 'vitepress'
import { highlightNef } from './theme/nef-highlight.mjs'

// The "Syntax Reference" section is mounted both under /reference/ and at the root-level /reference/034_syntax; the two entries must stay identical.
const languageSidebar = [
  {
    text: '语法参考',
    items: [
      { text: '语法参考总览', link: '/reference/033_index' },
      { text: '语法速查', link: '/reference/034_syntax' },
      { text: '类型一览', link: '/reference/035_types' },
      { text: '值与存放', link: '/reference/038_memory' },
      { text: '函数与调用', link: '/reference/039_functions' },
      { text: '语句与块', link: '/reference/036_statements' },
      { text: '容器', link: '/reference/037_containers' },
      { text: '定义', link: '/reference/040_definitions' },
      { text: '出错的时候', link: '/reference/041_errors' },
      { text: '多个文件', link: '/reference/042_modules' },
      { text: '术语表', link: '/reference/043_glossary' }
    ]
  }
]

const toolsSidebar = [
  {
    text: '工具与调试',
    items: [
      { text: '命令行工具', link: '/tools/059_cli' },
      { text: '错误信息索引', link: '/tools/060_errors' },
      { text: '编辑器与调试', link: '/tools/061_editors' }
    ]
  }
]

const libsSidebar = [
  {
    text: '库',
    items: [
      { text: '浏览器驱动库 web_test', link: '/libs/062_web_test' },
      { text: '用例运行层 test_run', link: '/libs/063_test_run' }
    ]
  }
]

// The base path comes from a build-time environment variable: a GitHub Pages project site is served under the repository-name path segment
// (the workflow passes BASE_PATH=/<repo>/). Leave it unset for a custom domain and the site is served from the root path.
const base = process.env.BASE_PATH ?? '/'

export default defineConfig({
  base,
  lang: 'zh-CN',
  title: 'Nef',
  titleTemplate: ':title | Nef',
  description: 'Nef 编译为机器码：无运行时依赖、无垃圾回收；类型与所有权在编译期确定。',
  cleanUrls: true,

  // The only exception to the numbering rule is the site home page, which must stay `index.md`. Every other page uses
  // `NNN_name.md`, but this one cannot: in practice neither frontmatter `route: /` nor config
  // `rewrites` (tried targets 'index', 'index.md', and '') produces the root path; dist only contains
  // `100_index.html`, and `/` returns 404. Keep the home page unnumbered and let every other URL follow its file name.
  lastUpdated: false,
  // site/README.md is the readme for this directory in the repository, meant for people browsing folders, not a web page.
  // If it is not excluded, the site gains a /README page that duplicates the home page; it also references other docs
  // inside the repository, and those paths are outside srcDir and fail the dead-link check.
  srcExclude: ['README.md'],

  head: [
    ['link', { rel: 'icon', href: `${base}favicon.svg` }],
    ['meta', { name: 'theme-color', content: '#c6402e' }]
  ],

  themeConfig: {
    siteTitle: 'Nef',
    // Paths starting with `/` get the site prefix from VitePress; adding base again produces a doubled prefix.
    logo: { light: '/logo.svg', dark: '/logo-dark.svg', alt: 'Nef' },
    nav: [
      { text: '入门指南', link: '/learn/021_index', activeMatch: '/learn/' },
      { text: '语法参考', link: '/reference/033_index', activeMatch: '/reference/' },
      { text: '标准库', link: '/stdlib/044_index', activeMatch: '/stdlib/' },
      { text: '库', link: '/libs/062_web_test', activeMatch: '/libs/' },
      {
        text: '工具与调试',
        items: [
          { text: '命令行工具', link: '/tools/059_cli' },
          { text: '错误信息索引', link: '/tools/060_errors' },
          { text: '编辑器与调试', link: '/tools/061_editors' }
        ]
      },
      { text: '关于', link: '/about/064_design' }
    ],
    sidebar: {
      '/learn/': [
        {
          text: '地基',
          items: [
            { text: '第 0 课：开始之前', link: '/learn/021_index' },
            { text: '第 1 课：应用与入口', link: '/learn/022_start' },
            { text: '第 2 课：变量与类型标注', link: '/learn/023_values' },
            { text: '第 3 课：数字与小数', link: '/learn/024_numbers' },
            { text: '第 4 课：文本与码点', link: '/learn/025_text' }
          ]
        },
        {
          // This is where the language diverges from other scripting languages, so it comes before control flow and containers:
          // arguments, fields, and boxing all rely on it, and meeting it only in a later lesson would be too late.
          text: '核心思维',
          items: [
            { text: '第 5 课：值的所有权', link: '/learn/026_ownership' },
            { text: '第 6 课：判断与循环', link: '/learn/027_flow' },
            { text: '第 7 课：容器类型', link: '/learn/028_collections' }
          ]
        },
        {
          text: '自定义类型',
          items: [
            { text: '第 8 课：自定义类型', link: '/learn/029_types' },
            { text: '第 9 课：接口与枚举', link: '/learn/030_contracts' }
          ]
        },
        {
          text: '工程化',
          items: [
            { text: '第 10 课：错误处理', link: '/learn/031_errors' },
            { text: '第 11 课：多文件组织', link: '/learn/032_files' }
          ]
        }
      ],
      '/reference/': languageSidebar,
      '/stdlib/': [
        {
          text: '标准库',
          items: [
            { text: '标准库总览', link: '/stdlib/044_index' },
            { text: '屏幕输出与输入', link: '/stdlib/045_console' },
            { text: '文本处理', link: '/stdlib/046_text' },
            { text: '字节块', link: '/stdlib/047_bytes' },
            { text: '数值与数学', link: '/stdlib/048_number' },
            { text: '列表·字典·集合', link: '/stdlib/049_containers' },
            { text: '读写文件', link: '/stdlib/050_file' },
            { text: '路径', link: '/stdlib/051_path' },
            { text: '环境变量与当前目录', link: '/stdlib/052_environment' },
            { text: '进程', link: '/stdlib/053_process' },
            { text: '时间', link: '/stdlib/054_time' },
            { text: '正则表达式', link: '/stdlib/055_regular_expression' },
            { text: '读写 JSON', link: '/stdlib/056_json' },
            { text: 'TCP 套接字', link: '/stdlib/057_net' },
            { text: 'HTTP 客户端', link: '/stdlib/058_http' },
            { text: '线程', link: '/stdlib/067_thread' },
            { text: '通道', link: '/stdlib/069_channel' }
          ]
        }
      ],
      '/libs/': libsSidebar,
      '/tools/': toolsSidebar,
      '/about/': [
        {
          text: '关于',
          items: [
            { text: '设计取舍', link: '/about/064_design' },
            { text: '许可与商标', link: '/about/065_license' },
            { text: '版本与兼容', link: '/about/066_versions' },
            { text: '已知限制', link: '/about/068_limits' }
          ]
        }
      ]
    },
    outline: { level: [2, 3], label: '本页小节' },
    docFooter: { prev: '上一页', next: '下一页' },
    search: { provider: 'local' },
    editLink: undefined,
    socialLinks: undefined,
    // The footer quote comes from Su Shi's "First Journey to the Red Cliff": "Between heaven and earth, every thing has its owner; if it is not ours, we should not take even a hair's breadth."
    // The second half states this language's rule: a value cannot be handed off unless held by its own name.
    footer: { message: '天地之间，物各有主；苟非吾之所有，虽一毫而莫取。' }
  },

  markdown: {
    lineNumbers: false,
    config(md) {
      const upstream = md.options.highlight
      md.options.highlight = (code, lang, attrs) => {
        // `nef` is used for package and library examples: the code compiles only together with `libs/`,
        // while the checker only runs blocks tagged `nf`, `nf-bad`, or `nf-frag`; pass the same highlighter here anyway.
        if (lang === 'nf' || lang === 'nf-frag' || lang === 'nf-bad' || lang === 'nef') return highlightNef(code)
        return upstream ? upstream(code, lang, attrs) : ''
      }
    }
  }
})
