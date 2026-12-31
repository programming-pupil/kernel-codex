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

## 本分支：第 101 课 旧的工具结果先缩短：读过的文件、跑过的测试，攒够一批，换成一句和路径

| | |
|---|---|
| 上一课 | `course/100-found-again` |
| 下一课 | 第 102 课 压缩（五）：服务端压缩与失败回退（写作中） |
| 本课的提交 | `git log --reverse --oneline course/100-found-again..course/101-shorten-old` |

修一个结算页，走了 25 封请求，最后一封两万 token，八成半是工具拿回来的，大多已经过时：改之前的文件，修好之前的报错。删掉一份，缓存就从那儿断，后面全要按没见过的价重付，那一封反而贵一倍多。这一课算清什么时候缩才划算，缩成什么样才不耽误事。

- 什么时候缩（`shorten/plan.go`）：旧结果白带掉的钱，够付一次重写了，就把能缩的一次全缩。不用猜后面还有几封，也没有数要挑；最坏大约付两份。便宜缓存的模型自己就等得久。
- 不等账的三种时候：缓存反正没了（放过半小时、换了模型、换了工具表）；快到压缩线，而且缩了够；旧图攒到 8 MB。
- 要重写多少，从服务器还认得的地方算（`promptcache.Reached`）：它只往回看 20 个存档点，长会话里从开头就断。
- 缩成什么样（`shorten/shorten.go`）：怎么完的、说出了毛病的行（最多 10 行）、全文在哪。叫工具的那一步不动，配对不断。
- 先存再缩（`spill.SaveWhole`）：没存过的先存一份；存不下全部，就不缩。
- 不缩的（`session/older.go`）：最近三次回信要来的、你回答它的话、省不下 200 token 的、没有文件的图。
- 接在自动压缩前面：缩了够就不写交接；不够就一份不缩，交接照着完整的写。
- 会话文件只追加一行 `tool_outputs_shortened`，原文一个字不动。续上、分叉、回滚和内存里一字不差。
- 预热之前先缩；长连接上前面改过，整份重发。
- 压缩以后，缩过的那几份在哪，`had_earlier` 一样会说，给当时就没读全的让位。
- 开关 `shortened_outputs`，默认开。
- 顺手修了第 90 课的一个毛病（`quota/keeper.go`）：回信等着写额度文件的时候电脑睡着了，醒来把别人写的新数当成假的扔掉，同一档又提醒一遍。

```console
$ kcodex exec "会员用满减券，结算页的价钱算错了……"
…
older tool results: 9 made short for the model (1 picture), about 13,642 tokens → about 6,141. Sent along so far, they have cost what it costs to be rid of them. All of it is in …
…
```

已知的口子：

- 缓存特别便宜、会话又特别长，它等得偏久：同一趟活走到 193 封，省 32%；固定攒满 5,000 token 的省 44%。换来的是最坏的时候不难看。
- 一轮中间换了工具表，那一封缓存也断了，现在认不出，错过一次白缩的机会。
- 续上旧会话时，不知道上回是什么工具表，不猜。
- 源码里正好写着 `error`、`failed` 的行也会留下来，多几行。
- 预热没成，也当成刚发过，那一封不会按「缓存没了」来缩。
- 缩过的图只说在哪，打开看到的是现在的文件。

和 Codex 不同：Codex v0.172 平时不缩，工具结果进历史那一刻截一次，往后不动；只有请服务器压缩、请求自己都装不下时，才从最新的往回把结果换成一句话。它也没有对应的开关。

```bash
make test
go test -race -v ./shorten ./promptcache ./spill ./history ./rollout
go test -race -v -run 'Shorten|LeftBehind' ./session ./kcodex ./cmd/kcodex
```

## 环境

- Go 1.25 或更新版本。
- 可选：[golangci-lint](https://golangci-lint.run/) v2。装了的话，本地可以跑 `golangci-lint run ./...`。

## 声明

kcodex 是用于学习的独立重写，不是 OpenAI 的官方项目，和 OpenAI 也没有关联。它的设计参照 OpenAI Codex（Apache-2.0 许可），详见 [NOTICE](NOTICE)。

本仓库没有附开源许可证，保留所有权利。欢迎阅读，也欢迎 fork 来学习；如果要转载或使用代码，请先通过知识星球联系作者。
