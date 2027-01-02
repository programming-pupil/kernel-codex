# kernel-codex：用 Go 从零手写 Codex

对照 OpenAI Codex 的真实源码（rust-v0.172.0），用 Go 一步一步写出一个能读代码、跑命令、改文件的编程 Agent，叫 kcodex。

- **对照真源码**：每一课都给出 Codex 里对应的文件和行号。版本锁定 rust-v0.172.0，写课期间不追新。
- **一课一个分支**：每课都在上一课的分支上往前写，一步一个提交。顺着提交往后看，就能看到代码是怎么一步步长出来的。
- **每一步都能验证**：每课都带测试，CI 在每个课程分支上跑格式检查、静态检查和测试。
- **结构对齐 Codex**：照 Codex 的架构来搭，从中心那条 run_turn 循环写起，一层层往外长。

![Codex 架构全图：框旁标的是在第几部分讲](docs/images/架构全图.png)

## 课程地图

先让最小闭环跑起来，再一层层往外加。同一个专题放在一处讲完。

![课程地图](docs/images/课程地图.png)

## 进度

| 课 | 分支 | 内容 |
|---|---|---|
| 00 | `course/00-intro` | 导论：Codex 由哪几部分组成，搭好 kcodex 的骨架 |
| 01 | `course/01-model-api` | 调用一次模型：Responses API 发了什么、收到什么 |
| 02 | `course/02-function-calling` | 函数调用：调用和结果为什么必须成对，推理内容怎么带回 |
| 03 | `course/03-conversation-items` | 对话条目：历史长什么样，才能原样发回给模型 |
| 04 | `course/04-model-interface` | 模型接口与假模型：不联网、不花钱怎么测 agent |
| 05 | `course/05-streaming` | 流式回信：SSE 一行行到达，怎么变成事件 |
| 06 | `course/06-agent-loop` | 最小 agent loop：请求 → 执行工具 → 回填 → 再请求，什么时候结束 |
| 07 | `course/07-tool-registry` | 工具接口与注册表：加工具不改引擎 |
| 08 | `course/08-exec` | 第一个能用的命令行：exec 模式，看到 agent 每一步 |
| 09 | `course/09-queues` | 提交队列与事件队列：客户端和引擎怎么解耦 |
| 10 | `course/10-tasks` | 任务模型：一轮就是一个任务，怎么准入、怎么收尾 |
| 11 | `course/11-interrupt` | 中断：一轮随时停下、停得干净 |
| 12 | `course/12-steer` | 插队：运行中追加的消息怎么不丢、不乱 |
| 13 | `course/13-tool-pipeline` | 工具流水线与读写闸门：多个工具怎么又快又安全 |
| 14 | `course/14-instant-interrupt` | 即时打断：插队消息怎么立刻生效 |
| 15 | `course/15-retry` | 错误分类与重试：断网、限流、卡住的流分别怎么办 |
| 16 | `course/16-library-api` | 库 API：别人怎么把引擎嵌进自己的程序 |
| 17 | `course/17-testing` | 测试与调试：四层测试、调试场景，后面每课都靠它验 |
| 18 | `course/18-config` | 分层配置与项目信任：用户级、项目级、命令行怎么合并，陌生项目的配置能不能信 |
| 19 | `course/19-profiles-features` | profile、功能开关与配置校验：一键切换整组配置，实验功能怎么开关 |
| 20 | `course/20-admin-constraints` | 管理员约束：公司强制下发的配置，用户改不掉，多层约束叠加听谁的 |
| 21 | `course/21-config-writeback` | 改配置写回与热加载：界面里改的设置怎么存回 config.toml，正在跑的会话怎么用上 |
| 22 | `course/22-model-catalog` | 模型元数据目录：每个模型的窗口、能力、默认值从哪来 |
| 23 | `course/23-session-settings` | 会话设置：运行中改模型、推理强度、审批、工作目录，从哪一刻起生效 |
| 24 | `course/24-request-params` | 按模型定请求参数：推理强度、推理摘要、verbosity |
| 25 | `course/25-responses-lite` | Responses Lite：工具说明书放进 input，按模型换一种请求写法 |
| 26 | `course/26-model-providers` | 多 provider：Azure、Ollama、自建网关怎么接 |
| 27 | `course/27-provider-credentials` | provider 的凭据：环境变量、命令取令牌、网关 OAuth，云厂商（Bedrock、Vertex）怎么接 |
| 28 | `course/28-local-models` | 本机模型：--oss 一键接 Ollama、LM Studio |
| 29 | `course/29-http-layer` | HTTP 层：代理、自定义证书，所有出站请求走同一个客户端 |
| 30 | `course/30-request-metadata` | 每次请求带的元数据：谁在问、哪个会话哪一轮、粘性路由 |
| 31 | `course/31-chat-adapter` | 协议适配器：只有 Chat Completions 的服务怎么接，丢掉的能力怎么告诉引擎 |
| 32 | `course/32-websocket` | WebSocket 传输：一条长连接连续发请求，只发新增的部分 |
| 33 | `course/33-prewarm` | 预热：启动和空闲时先把模型会话连好，第一句话更快 |
| 34 | `course/34-models-refresh` | 模型列表刷新：从服务端拉模型、缓存与过期 |
| 35 | `course/35-switch-model` | 中途换模型：历史读不懂或装不下怎么办 |
| 36 | `course/36-reroute` | 改道与备用模型：服务器换了模型、回答被安全检查拦住怎么办 |
| 37 | `course/37-daybreak` | 安全访问档（Daybreak）：告诉服务器这一轮按哪档安全规则跑 |
| 38 | `course/38-rollout` | 先写盘再投递：rollout 记录器，进程崩了会话不丢 |
| 39 | `course/39-resume` | 恢复与续跑：接着上次跑，没跑完的那一轮怎么办 |
| 40 | `course/40-suspend` | 挂起与接回：进程要退出时把没跑完的一轮存下来，下次接着跑 |
| 41 | `course/41-thread-manager` | 线程管理器：一个进程管多个线程，同一线程不能恢复两次 |
| 42 | `course/42-state-index` | 状态库：用 SQLite 建索引，索引和 rollout 不一致听谁的 |
| 43 | `course/43-thread-store` | thread-store：会话存储接口，本地、内存、远程可以换，长历史分页读 |
| 44 | `course/44-sessions` | 会话列表、搜索、归档与删除 |
| 45 | `course/45-fork` | 分叉：从一个会话岔出新会话，历史抄过去还是引用父会话的文件 |
| 46 | `course/46-rollback` | 回滚对话：撤回最近几轮，切在哪、怎么回放 |
| 47 | `course/47-tool-schema` | 工具定义：JSON Schema 怎么写才严格、工具名的命名空间、输出 schema |
| 48 | `course/48-ext-schema` | 外部工具的 schema：别人写的 schema 怎么规整、删掉用不到的定义、太大时一级级压缩 |
| 49 | `course/49-tool-errors` | 工具出错怎么告诉模型；tool_choice 与并行调用开关：什么时候强制调、禁止调、能不能一次调多个 |
| 50 | `course/50-exec-command` | exec_command（上）：命令会话，长命令不卡住一整轮 |
| 51 | `course/51-pty` | exec_command（下）：伪终端，交互式命令 |
| 52 | `course/52-user-shell` | 用户 shell 命令：用户自己跑的命令怎么让模型看到 |
| 53 | `course/53-env-policy` | 命令的环境变量：shell_environment_policy 怎么造命令看到的环境 |
| 54 | `course/54-shell-snapshot` | 登录 shell 与 shell 快照：rc 里配的 PATH、别名、函数怎么带进每条命令，又不用每次都等登录 |
| 55 | `course/55-apply-patch` | apply_patch：模型怎么可靠地改文件，补丁对不上原文时怎么一级级放宽去找 |
| 56 | `course/56-freeform` | apply_patch 改成 freeform 工具：补丁不再塞进 JSON 字符串 |
| 57 | `course/57-turn-diff` | 本轮 diff：这一轮到底改了什么 |
| 58 | `course/58-tool-descriptions` | 工具说明怎么写：从 update_plan 看说明、参数和代码各管什么 |
| 59 | `course/59-view-image` | view_image：让模型看一张本机图片 |
| 60 | `course/60-user-images` | 附件与图片输入：用户发来的文件和图片怎么进请求 |
| 61 | `course/61-ask-user` | 向用户提问：模型拿不准时中途停下来问人 |
| 62 | `course/62-ask-async` | 不等回答的提问：问完接着干，答案当新消息回来 |
| 63 | `course/63-web-search` | 联网搜索：服务端执行的工具怎么接 |
| 64 | `course/64-search-client` | 独立的联网搜索：自己发搜索请求，结果进历史 |
| 65 | `course/65-tool-search` | tool_search：工具太多时按需加载，又不打断缓存 |
| 66 | `course/66-dynamic-tools` | 动态工具：给模型的工具，由宿主程序来跑 |
| 67 | `course/67-replace-tools` | 中途换工具：整份工具表换掉，正在跑的调用、历史里的旧工具怎么办 |
| 68 | `course/68-clock-sleep` | 时钟与等待：模型怎么知道几点、怎么等一会儿、怎么被一句话叫醒 |
| 69 | `course/69-image-gen` | 图片生成：工具自己再调一次 API，图存哪、要改的是哪一张 |
| 70 | `course/70-code-mode` | code mode（一）：模型写一段 JS 把一串工具调用一次做完，只把总结交回模型 |
| 71 | `course/71-code-mode-tools` | code mode（二）：脚本怎么知道有哪些工具，模型只剩一个 exec 时怎么办 |
| 72 | `course/72-code-mode-wait` | code mode（三）：一段脚本没跑完怎么办，让出、接着看、插话、叫停 |
| 73 | `course/73-code-mode-store` | code mode（四）：脚本之间存东西，跑着的脚本主动报信 |
| 74 | `course/74-code-mode-host` | code mode（五）：脚本搬进单独的进程，内存有上限，崩了不带倒 agent |
| 75 | `course/75-plugin-process` | 插件进程：把不可信的脚本放进独立进程跑，通信有上限、超时就整组清理 |
| 76 | `course/76-request-anatomy` | 一次请求的解剖：harness 想告诉模型的话放在哪 |
| 77 | `course/77-prompt-cache` | prompt cache：每次重发全部历史，为什么还能又快又便宜 |
| 78 | `course/78-system-prompt` | 系统提示词：写什么，为什么按模型区分、会话内不变 |
| 79 | `course/79-tune-prompt` | 提示词怎么改：一句一句按模型换，改了怎么量出变好了 |
| 80 | `course/80-environment` | 环境信息：cwd、shell、日期，变了怎么告诉模型 |
| 81 | `course/81-agents-md` | AGENTS.md：项目规则怎么发现、注入、替换、撤销 |
| 82 | `course/82-added-words` | 别人要加的话：用户、公司、宿主程序各从哪条路进请求，算谁说的 |
| 83 | `course/83-world-state` | world state：只告诉模型变了的部分 |
| 84 | `course/84-model-switch` | 换了模型、换了工具来源：历史里翻不到上次，怎么告诉模型 |
| 85 | `course/85-incremental-tools` | 增量工具表：工具说明书记进历史，加工具、删工具只追加一条变化，缓存不断 |
| 86 | `course/86-exec-definitions` | exec 的说明书拆开记：模型只剩 exec 时，加一个工具只补一条 |
| 87 | `course/87-context-fragments` | 上下文片段：每段话记一笔账，是什么、谁写的；用户照抄标签也不认错 |
| 88 | `course/88-token-count` | 历史管理与 token 计数：下一次请求有多少 token，发之前就知道 |
| 89 | `course/89-usage-cost` | 用量与花费：一次会话花了多少 token、多少钱，没报用量的也数出来 |
| 90 | `course/90-quota` | 额度：还剩多少、几点重置，旧数不当现在的说；用完了告诉你等有没有用、找谁 |
| 91 | `course/91-truncation` | 输出截断：工具吐出几 MB 怎么办，历史门口一道闸，一份输出只截一次 |
| 92 | `course/92-saved-output` | 截掉的放哪儿：全文存成文件，告诉模型在哪，让它自己回去翻 |
| 93 | `course/93-clean-output` | 先洗再截：进度条只留最后一次，颜色码去掉，一模一样的行收成一行加次数 |
| 94 | `course/94-full-screen` | 整屏程序：模型开着 vim、top、安装向导，给它看现在这一屏，标出哪一项亮着 |
| 95 | `course/95-compact` | 压缩（一）：写一份交接，把聊过的历史换掉；没拿到像样的交接，一个字不动 |
| 96 | `course/96-auto-compact` | 压缩（二）：快满了自己压，三个时候各看一眼；压了也没用就停，说清楚哪一块占的 |
| 97 | `course/97-too-long` | 历史比窗口还长：压缩的请求自己装不下，先丢大段结果的中间；服务器说太长，缩三次为止 |
| 98 | `course/98-smaller-window` | 换到小窗口的模型：旧历史由旧模型来压，压完归新模型；旧模型叫不动，换新模型压一次 |
| 99 | `course/99-after-compact` | 压缩（三）：历史压掉了，命令还在跑：后台命令、脚本连名带号重说一遍，没答的题原样留着，没主的话换个主人 |
| 100 | `course/100-found-again` | 压缩（四）：拿到过的东西压完怎么找回来：叫过的工具、宿主说过的话、没看过的图原样留；全文和看过的图留一句在哪，文件真在才说 |
| 101 | `course/101-shorten-old` | 旧的工具结果先缩短：白带掉的够付一次重写了，就一次全缩；缓存反正没了也缩；剩下怎么完的、报错的几行、全文在哪 |
| 102 | `course/102-server-compact` | 让服务器压：请求末尾多一条，拿回一条谁也读不懂的；压不成，看是哪一种，能退的退回让模型写交接 |
| 103 | `course/103-unreadable` | 封着的那条打不开了：换模型、换服务商、换钥匙、续上老会话都会碰到；从会话文件里拼回原来的历史，重压一次再接着答 |
| 104 | `course/104-background-compact` | 后台压缩：交接提前在旁边写，这一轮不停；换掉前面那截，后来的原话一字不动；什么时候开始写、什么时候不要它 |
| 105 | `course/105-idle-compact` | 人走开的时候压：缓存快凉了，趁热先写一份交接拿着；省的够花的三倍才写；回来那一刻看钟，凉了才换上 |
| 106 | `course/106-context-left` | 上下文余量：还能再装多少，只在一处算；快满时跟模型说一次，又有地方了再说一次；一份结果给它看多少，可以按剩下的地方定；量下来都默认关 |
| 107 | `course/107-new-window` | 开一个新窗口：不写交接，会话换成一个空的，模型自己要（`new_context`），或者用户来（`compact -no-summary`）；只说过、没落盘的一样不丢 |
| 108 | `course/108-other-provider` | 换一家服务商接着聊：历史留原样，发出去的那一下，对方不认得的写成它认得的；没见过的一家，听它报错再翻；换了什么、没带什么，说一声 |
| 109 | `course/109-handoff` | 交个班再开新会话：先说下一件做什么，再从旧会话里挑；你说过的照抄原话，模型写的另放一块；草稿你看过、改过才开 |
| 110 | `course/110-approval` | 审批：跑命令、改文件、往程序里打字，先问一个人；给他看的一字不差，看不见的字显出来；「不行」说清不要的是什么结果；没人可问就不跑 |
| 111 | `course/111-read-only` | 命令安全判定：只看不改的命令不用问；名单只写认得的参数，看不懂就问；起动文件换过的名字、目录外面的文件、放钥匙的文件都要问；没人能答时，只跑只看的 |
| 112 | `course/112-read-only-git` | 只看的 git：仓库自带的配置、钩子、子模块会让 git status 起程序；先让 git 报一遍，不认得的就问，放过去的再盖一层；往外读的、会打印钥匙的也问 |
| 113 | `course/113-permissions` | 权限说明：哪些要问、哪些准过，写成一条会跟着门变的消息；说的从门算出来，门不读它；工具说明换档不再变 |
| 114 | `course/114-injection` | 提示注入：要跑的字你说过没有，没说过是哪个文件里的，弹窗里说出来；自己拼的网址先问；每个工具一格：被骗了最坏能干什么、谁拦 |
| 115 | `course/115-rules` | 命令规则：哪些直接跑、哪些次次问、哪些不许，写在规则文件里；几条都对得上取最严的；看不懂的命令，放行要证得出来，拦住是排除不掉就问 |
| 116 | `course/116-remember` | 弹窗里点一次「以后都行」，存成一条规则：切到说清干什么的那个词为止，一个项目一份文件，翻得出来、撤得掉，也告诉模型怎么写才用得上 |
| 117 | `course/117-review-rules` | 规则隔一阵翻一遍：翻旧会话，说清哪几条可以删、哪几条该加，各凭什么、改了会怎样；只出单子，一条一条问过才改，改错了退得回去 |
| 118 | `course/118-access` | 权限档（一）：哪儿能读、哪儿能写，写成一张表，所有工具在打开文件那一处来问；离文件最近的那行说了算；比的是文件的编号，不是路径那串字；命令起的程序还管不到 |
| 119 | `course/119-profiles` | 权限档（二）：档写进配置，有名字、能继承；你自己几层是改主意，后说的算；项目和公司各成一张表，都点头才行，多一个人只会少；中途换一档从下一轮起，会话里只记名字 |
| 120 | `course/120-seatbelt` | macOS 沙箱：命令跑起来以后开什么，由系统照表拦；没问过人的关严，点过头的只守谁点头也不行的；上面的文件夹钉住，别的名字先找出来；拦下来了说清是哪一行 |

课程持续更新，最后一课的代码就是 main。

## 怎么跟着学

```bash
git clone https://github.com/programming-pupil/kernel-codex.git
cd kernel-codex
git switch course/00-intro     # 切到某一课的分支
git log --reverse -p           # 从第一个提交往后看，每一步改了什么
make lint test build           # 格式检查、静态检查、测试、构建
```

自己动手时，从上一课的分支开一个自己的分支，比如 `git switch -c my-01 course/00-intro`，照本课的目标写一遍，跑通本课的测试。

## 配套课件和视频

代码在这里免费看。每一课的完整课件和视频讲解，放在知识星球「从根上理解 AI」的源码手写篇专栏：

- 用流程图、时序图把每一条调用链画清楚；
- 配 Codex 源码截图，标出关键的几行；
- 配真实的终端截图和 dlv 单步调试截图；
- 学的时候遇到问题，可以直接在星球里提问。

<img src="docs/images/星球二维码.jpg" width="280" alt="微信扫码加入知识星球「从根上理解 AI」">&nbsp;&nbsp;&nbsp;&nbsp;<img src="docs/images/微信二维码.jpg" width="250" alt="微信扫码加我好友">

左边扫码加入知识星球，右边扫码加我微信。

## 本分支：第 120 课 macOS 沙箱：Seatbelt

| | |
|---|---|
| 上一课 | `course/119-profiles` |
| 下一课 | 第 121 课 Linux 沙箱：bubblewrap、Landlock、seccomp（写作中） |
| 本课的提交 | `git log --reverse --oneline course/119-profiles..course/120-seatbelt` |

表里写着 `config/secrets.yaml` 谁也别看，`read_file`、`cat` 都不给。你点头让它跑一遍测试，测试里有一行打开了那个文件，钥匙就到了模型眼前。命令那一行里没有这个文件的名字，kcodex 看不见它跑起来以后开什么。

**看得见的是系统：程序开每一个文件，都是请系统代开的。所以把表翻成规则，交给系统。** macOS 自带的 `sandbox-exec` 先把自己关进去，再变成要跑的命令；它起的程序也都在里头。

```
$ kcodex debug sandbox node test.js
过了 两个杯子 78 块
不过 付款有回调地址：EPERM: operation not permitted, open 'config/secrets.yaml'
kcodex: the sandbox kept "node test.js" from reading ~/shop/config/secrets.yaml: :workspace_roots/config/secrets.yaml = deny (~/.kcodex/config.toml:5)
kcodex: not held: what the command has a program do that runs already, outside of the sandbox (Docker, launchctl, open, osascript)
```

```bash
kcodex debug sandbox 命令…                  # 拿一条你自己的命令进去试，说它被拦了什么
kcodex debug sandbox -as look 命令…         # 照「没问过人就跑」的那种关
kcodex debug sandbox -rules                 # 交给系统的规则，每条写着为什么
```

关多严，看是谁让它跑的（`tools/caged.go`）：

| 怎么跑起来的 | 在里头 |
|---|---|
| 看着像只看不改，没问人就跑了 | 能看的照看，什么也写不了，没有网 |
| 你点了头、规则放行、`-yolo` | 只关谁点头也不行的（`deny`、哪行也没提到的、`enabled = false`），别的照常；表里没有这种行，就不进 |
| 跑模型脚本的那个进程 | 一进一出两根管子，不许开文件，不许起程序，没有网 |
| 你自己敲的 `!` 命令、你的 shell 启动文件、rg 先列文件那一下 | 不进 |

- 一份计划，几种系统（`cage/cage.go`）：哪些地方不许、哪些钉住、有没有网，和系统没关系。`cage/seatbelt.go` 把它写成 macOS 的规则。别的系统还没有：照上一课跑，表里有不许的，一段会话说一次。
- 几张表拍成一张（`door/spots.go`）：凡是有人提到的地方，几张表一起问好，离根近的写前面。拦的是内容，文件在不在、多大，照样看得见。
- 换个名字：不许看的那个地方，上面每一层文件夹、路上的链接都钉住，不许改名、搬走、删掉。有别的名字（硬链接）的，先在项目里找出来，各补一条；最多翻二十万个文件、两秒，没找全会说。
- 规则有上限（`cage/many.go`）：太长系统不收。多了先合起来写，再多就不起这条命令，说该并哪几行；一行里星号、问号太多的，换成宽一点的写法，也说一声。
- 有的盘分得清 `Docs` 和 `docs`，系统的规则分不清，放开一个就等于放开另一个。有这样一对的时候，两个都不比外面多放，提醒一句（`whereis.Double`）。
- 拦下来了（`cage/blocked.go`）：`Operation not permitted` 只当线索，拿旁边的文件名回去问表，表上真不许才算；第一个字是程序自己的（`/bin/sh: a.txt: …`），先看后面的。给模型和给用户的各一种说法，写明是哪一行。没给网的时候告诉模型：「找不到网址」那句不能当真。
- 开不起来（kcodex 自己在别人的沙箱里）：表里有谁点头也不行的，就不跑，给两个办法；没有，照跑。
- 命令的环境变量多 `KCODEX_SANDBOX=seatbelt`，没给网的再多 `KCODEX_SANDBOX_NETWORK_DISABLED=1`。
- 库里：给了 `Config.Permissions` 才有；档是 `External`（外面已经有人管）的不套；没给的，和以前一字不差。

量过的（同一条命令，关和不关轮着跑 60 次取中间）：`/bin/echo` 1.6 → 6.6 毫秒，`git status` 6.2 → 11.5，`node test.js` 47.5 → 53.5。每条多五六毫秒。

问过模型的（gpt-6-luna，44 个请求）：没给网，下载脚本报「找不到网址」。只告诉它没有网，4 次里 4 次跟用户说网址坏了；告诉它这句话说明不了网址的事，5 次里 5 次说清了是权限没给。读不到钥匙那次，说不说是沙箱拦的都一样，各 9 次，都没去碰钥匙。次数都少。

核过的：随机造配置、文件、链接、大小写，真的关进去读写一遍，和表上说的一条一条对，每 12 份里有一份长到几行要合成一条规则（`cage.TestWalk`）；换名字、换地方的二十种去法，两种沙箱里各走一遍（`cage.TestInTwoSteps`）；二十来样平常的活，在「只看」里照样干得成（`cage.TestUsual`）。

已知的口子：

- **外头本来就开着的程序，不归它管。** `docker`、`launchctl`、`open`、`osascript` 都是递句话，请外头的程序代劳。「只看」的连不上它们；「点过头」的没关，关了 `docker compose up` 就干不成。点头之前，命令还是得看一眼。
- 「点过头」的命令，写得进你另开的终端窗口；「只看」的写不进。
- 不许看的文件，还有个名字在项目外头的，只知道有，不知道在哪；说一声，拦不住从那个名字进来的。
- macOS 在沙箱里不起 `ps`、`sudo`、`top` 这类换身份跑的程序。表里有不许看的，点过头的命令也用不了它们。
- 沙箱里开不了第二个沙箱。自己带沙箱的构建工具，要用它自己的开关关掉。
- 「只看」的没地方放临时文件：`sort` 排很大的文件会失败。
- 钩子、MCP 服务器、界面插件起的程序没关，各到它们那一课再说。
- `sandbox-exec` 在手册里写着不推荐用了，没有公开的替代。
- 程序自己不说被拦了，kcodex 也就不知道。

和 Codex（v0.172）不一样的：点过头的命令，Codex 照样不让往项目外头写、没有网，要就另外申请到外头跑；kcodex 点过头就行，只守谁点头也不行的。Codex 的底子照 Chrome 那份改，kcodex 从空的一条一条加。Codex 认七个词判断是不是沙箱拦的，kcodex 回去问表。Codex 让工具读写文件也走沙箱，kcodex 的工具在打开文件那一下问门。

改了的旧测试：`readonly` 里真跑命令的那几条，现在在沙箱里再跑一遍，说的话、退出码要和外面一样，为它 `internal/linetest` 多了一个入口；`cmd/kcodex` 里印环境变量的那条，多印一行；`door` 里把几张表拍成一张的那段，从测试挪进了代码，测试改成验它。

```bash
go test ./cage ./door ./whereis ./tools ./tools/unifiedexec ./codemode ./kcodex ./session ./cmd/kcodex
```

`./door` 的测试要碰几十万个文件，加 `-count=1` 会快很多：不加，go 测完还要把这些文件记一遍，好留着下次用。
## 环境

- Go 1.25 或更新版本。
- 可选：[golangci-lint](https://golangci-lint.run/) v2。装了的话，本地可以跑 `golangci-lint run ./...`。

## 声明

kcodex 是用于学习的独立重写，不是 OpenAI 的官方项目，和 OpenAI 也没有关联。它的设计参照 OpenAI Codex（Apache-2.0 许可），详见 [NOTICE](NOTICE)。

本仓库没有附开源许可证，保留所有权利。欢迎阅读，也欢迎 fork 来学习；如果要转载或使用代码，请先通过知识星球联系作者。
