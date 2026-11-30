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
| 09 | 写作中 | 提交队列与事件队列：客户端和引擎怎么解耦 |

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

## 本分支：第 8 课 第一个能用的命令行

| | |
|---|---|
| 上一课 | `course/07-tool-registry` |
| 下一课 | 第 9 课 提交队列与事件队列（写作中） |
| 本课的提交 | `git log --reverse --oneline course/07-tool-registry..course/08-exec` |

这一课有了第一个给人用的命令：`kcodex exec`。它跑一轮，和 `debug turn` 一样，但按用户要看的样子印：每一步写 stderr，最终回答单独写 stdout。

- 两条流：过程（模型说的话、调了什么工具、跑了多久、结果的头几行、用了多少 token）写 stderr；回答写 stdout。`> answer.md`、`$(…)`、管道只拿到回答。stdout 和 stderr 是同一个终端时，回答已经在过程里了，不印第二遍。
- 提示词从哪来：参数；参数是 `-` 或没给时读 stdin；给了参数、stdin 又是管道，管道里的内容拼在下面一个 `<stdin>` 块里，`git diff | kcodex exec "审一下这个改动"`。终端上什么都没给是用法错。
- 退出码：一轮正常结束 0（有回答就在 stdout 上），一轮失败或被 Ctrl+C 停下 1，命令行或提示词不对 2。
- 引擎多报一个事件 `ToolStarted`：工具开跑之前报一声，跑完照旧报 `ToolDone`，看的人知道现在在跑什么、跑了多久。上一课的测试一行没改。
- 颜色：只在终端上上色，`-color auto|always|never`，认 `NO_COLOR`。

问一个要看文件的问题，回答写进文件：

```bash
export OPENAI_API_KEY=你的钥匙
go build -o bin/kcodex ./cmd/kcodex
./bin/kcodex exec "tools 包里有哪些工具？各干什么？" > answer.md
cat answer.md
```

把别的命令的输出交给它：

```bash
go test ./... 2>&1 | ./bin/kcodex exec "测试都过了吗？哪个包最慢？"
```

不联网、不要钥匙：`go test ./cmd/kcodex -run 'TestExec|TestReadPrompt' -v` 用假模型演一轮的九种走法、提示词的几种来源、印出来的每一步；`TestExecProcess*` 把测试程序自己当成 kcodex 起子进程，连本机的假服务，查真管道、真退出码、真 Ctrl+C。`go test ./engine -run TestRunTurnToolStarted -v` 查工具开跑、跑完两个事件的顺序。

## 环境

- Go 1.25 或更新版本。
- 可选：[golangci-lint](https://golangci-lint.run/) v2。装了的话，本地可以跑 `golangci-lint run ./...`。

## 声明

kcodex 是用于学习的独立重写，不是 OpenAI 的官方项目，和 OpenAI 也没有关联。它的设计参照 OpenAI Codex（Apache-2.0 许可），详见 [NOTICE](NOTICE)。

本仓库没有附开源许可证，保留所有权利。欢迎阅读，也欢迎 fork 来学习；如果要转载或使用代码，请先通过知识星球联系作者。
