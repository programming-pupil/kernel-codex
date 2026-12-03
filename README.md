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
| 21 | 写作中 | 改配置写回与热加载：界面里改的设置怎么存回 config.toml，文件改了不重启就生效 |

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

## 本分支：第 20 课 管理员约束

| | |
|---|---|
| 上一课 | `course/19-profiles-features` |
| 下一课 | 第 21 课 改配置写回与热加载（写作中） |
| 本课的提交 | `git log --reverse --oneline course/19-profiles-features..course/20-admin-constraints` |

前两课的配置层都是默认值：高的一层盖掉低的，用户管着最高的几层，命令行最后说了算。这一课加管理员说了算的东西：公司要求的，用户改不掉。

- `requirements.toml`：和系统层的 `config.toml` 放一起（`/etc/kcodex/requirements.toml`）。它不是一层配置：各层先合并，再拿它来管结果。它管值有三种写法：`allowed_models` 是允许列表，配的模型不在里面就退回第一个；`openai_base_url` 指定一个值，配置、命令行、`OPENAI_BASE_URL` 都改不了；`[features]` 把功能开关钉死开或关。没写的键不管。
- 每个被换掉的值都有一条警告，说用户在哪层配了什么，被哪条约束、从哪来的换掉。约束里写了 kcodex 不认识的键，也警告。
- `managed_config.toml`：也在 `/etc/kcodex/`，有这个文件才多一层，压在命令行之上；定项目根和项目信任之前就合进来，管理员能把一个项目标成不信任。它只定启动时的值，命令行也盖不掉；它不是约束，不拦以后在运行中改设置。
- 配置服务器：`requirements.toml` 里写 `[config_server] base_url`，kcodex 启动时去 `base_url/kcodex/config/bundle` 取一包片段：配置片段是系统层和用户层之间的几层，约束片段叠在本机约束之上。多层约束像配置一样合并：高的一层整个换掉列表，表按键合并，不求交集。取不到（连不上、不是 200、不是 JSON、片段不是 TOML）就不启动。只有本机的 `requirements.toml` 能指定配置服务器。
- `kcodex debug config` 多一节，列出每层约束和每条生效的约束来自哪层；生效的值按约束算，被换掉的写着原来是哪层设的什么；信任那行写着是哪层定的。`kcodex features list` 在被钉死的开关后面写着是哪层约束钉的。
- 系统层的路径在测试里换成临时目录，测试不读不写本机的 `/etc`。没加新的第三方依赖。旧的测试文件一个没改。
- 分支的第一个提交和约束无关，修了第 16 课门面 `Run` 的一个竞争：`StartTurn` 返回前这一轮可能已经开跑、模型已经被调到，`Run` 却还没记下轮次 id，这时 `Steer` 会回 `ErrNoTurn`，`TestSteer` 因此偶尔红。现在 `Run` 开这一轮前先挂一个 channel，记下 id 再关掉，`Steer` 见它挂着就等它关了再取 id。`kcodex/steer_test.go` 用闸门把 `Run` 停在这个空当里，每次都测得到。

```bash
make test
go test -run 'Requir|Managed|Cloud|ConfigServer|Pinned' -v ./config ./cmd/kcodex
go test -race -run '^TestSteer' -v ./kcodex                   # 插话和 Run 的竞争
go run ./cmd/kcodex debug config      # 有 /etc/kcodex/requirements.toml 时多一节约束
go run ./cmd/kcodex features list
```

## 环境

- Go 1.25 或更新版本。
- 可选：[golangci-lint](https://golangci-lint.run/) v2。装了的话，本地可以跑 `golangci-lint run ./...`。

## 声明

kcodex 是用于学习的独立重写，不是 OpenAI 的官方项目，和 OpenAI 也没有关联。它的设计参照 OpenAI Codex（Apache-2.0 许可），详见 [NOTICE](NOTICE)。

本仓库没有附开源许可证，保留所有权利。欢迎阅读，也欢迎 fork 来学习；如果要转载或使用代码，请先通过知识星球联系作者。
