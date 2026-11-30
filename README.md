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
| 08 | 写作中 | 第一个能用的命令行：exec 模式，看到 agent 每一步 |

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

## 本分支：第 7 课 工具接口与注册表

| | |
|---|---|
| 上一课 | `course/06-agent-loop` |
| 下一课 | 第 8 课 第一个能用的命令行（写作中） |
| 本课的提交 | `git log --reverse --oneline course/06-agent-loop..course/07-tool-registry` |

这一课给工具安一个家：加一个工具，只写一个文件、在工具表里加一行，引擎一行不改。

- `tools.Tool`：一个工具两个方法。`Spec` 是模型看到的说明书，`Handle` 跑一次调用。两半绑在一个值上，不会一半改了另一半忘了改。
- `tools.Call`：工具拿到的调用是一个结构体，以后要给工具更多东西，加字段就行，不用改每个工具。
- `tools.New`：用泛型把参数先解码成结构体；解不开就回一句错误，工具的代码不会跑。
- `tools.Registry`：启动时建好、不再变。重名、没名字的工具在启动时就报错；`Specs` 按注册的顺序给出说明书，每次都一样；`Run` 按名字找到工具，永远回一个结果：调了没有的工具、参数不对、工具报错，甚至工具 panic，都回 `error: …`。
- 引擎没改：`Run` 的签名就是 `engine.Config` 的 `RunTool`，注册表把说明书和执行一起交给上一课的引擎。
- 两个内置工具：`read_file`（从命令里搬过来）和新加的 `list_dir`（列一个目录）。`cmd/kcodex/tools.go` 的 `builtinTools` 是 `debug turn` 的工具表。

看模型先列目录、再读文件：

```bash
export OPENAI_API_KEY=你的钥匙
go run ./cmd/kcodex debug turn "kcodex debug 有哪些子命令？从 cmd/kcodex 目录看起。"
```

工具表的顺序为什么要定死：`-x reverse-tools` 在这一轮之后把最后一个请求再发三次（原样、工具倒过来、倒过来再一次），比一比命中缓存的 token 数（多发 3 个请求）。

```bash
go run ./cmd/kcodex debug turn -x reverse-tools "kcodex debug 有哪些子命令？从 cmd/kcodex 目录看起。"
```

不联网、不要钥匙：`go test ./tools -v` 测接口和注册表（重名、顺序、出错和 panic 都回一个结果），还有拿注册表跑上一课的引擎；`go test ./cmd/kcodex -run 'TestBuiltinTools|TestDebugTurn' -v` 把每个内置工具按规矩查一遍，再用假模型演「先列目录、再读文件」。

偶尔拿真接口对一对（和上一课一样，发 8 个请求左右，要钥匙）：

```bash
make live
```

## 环境

- Go 1.25 或更新版本。
- 可选：[golangci-lint](https://golangci-lint.run/) v2。装了的话，本地可以跑 `golangci-lint run ./...`。

## 声明

kcodex 是用于学习的独立重写，不是 OpenAI 的官方项目，和 OpenAI 也没有关联。它的设计参照 OpenAI Codex（Apache-2.0 许可），详见 [NOTICE](NOTICE)。

本仓库没有附开源许可证，保留所有权利。欢迎阅读，也欢迎 fork 来学习；如果要转载或使用代码，请先通过知识星球联系作者。
