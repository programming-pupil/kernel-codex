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
| 19 | 写作中 | profile、功能开关与配置校验：一键切换整组配置，实验功能怎么开关 |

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

## 本分支：第 18 课 分层配置与项目信任

| | |
|---|---|
| 上一课 | `course/17-testing` |
| 下一课 | 第 19 课 profile、功能开关与配置校验（写作中） |
| 本课的提交 | `git log --reverse --oneline course/17-testing..course/18-config` |

到上一课为止，用哪个模型、推理多用力、请求发往哪，只能靠命令行参数和环境变量，每次跑都得带上。这一课加一个 `config` 包：设置从几层 TOML 文件里读，一层压一层。

- 五层，从低到高：kcodex 内置的默认值、`/etc/kcodex/config.toml`、kcodex 家目录里的 `config.toml`（`$KCODEX_HOME`，没设就是 `~/.kcodex`）、项目里的 `.kcodex/config.toml`、命令行。表逐个键合并，别的值（数组也算）整个替换。
- 命令行 `-c key=value`：键按点拆开，值按 TOML 读，读不成就当字符串；`-m`、`-e` 压在 `-c` 上面。
- 项目层：从当前目录往上找带 `.git` 的文件夹当项目根，根到当前目录之间每个 `.kcodex/` 都是一层，离当前目录越近越优先。只有用户信任的项目才用：信不信写在用户自己的 `config.toml` 里，`[projects."项目根"] trust_level = "trusted"`，项目自己的文件说了不算。没信任的照样读出来，标上为什么没用。
- 信任了也有几个键项目不能设：`openai_base_url` 这类决定钥匙发往哪的，丢掉并警告。
- `kcodex exec` 遇到没信任的项目照常跑，在 stderr 说哪份配置没用上、怎么信任；`-trust` 把项目记进用户的 `config.toml`，这次就生效。
- `kcodex debug config` 列出项目根、信任、每一层，和每个生效的值来自哪一层。
- 第一个第三方依赖：`github.com/pelletier/go-toml/v2`，读 TOML。
- 旧的测试文件一个没改。`cmd/kcodex` 的测试把 `KCODEX_HOME` 指到 `testdata/kcodex-home`，本机的 `~/.kcodex` 影响不到它们。

```bash
make test
go run ./cmd/kcodex debug config
go run ./cmd/kcodex debug config -c model_reasoning_effort=high
```

## 环境

- Go 1.25 或更新版本。
- 可选：[golangci-lint](https://golangci-lint.run/) v2。装了的话，本地可以跑 `golangci-lint run ./...`。

## 声明

kcodex 是用于学习的独立重写，不是 OpenAI 的官方项目，和 OpenAI 也没有关联。它的设计参照 OpenAI Codex（Apache-2.0 许可），详见 [NOTICE](NOTICE)。

本仓库没有附开源许可证，保留所有权利。欢迎阅读，也欢迎 fork 来学习；如果要转载或使用代码，请先通过知识星球联系作者。
