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
| 30 | 写作中 | 每次请求带的元数据：谁在问、哪个会话哪一轮、粘性路由 |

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

## 本分支：第 29 课 HTTP 层

| | |
|---|---|
| 上一课 | `course/28-local-models` |
| 下一课 | 第 30 课 每次请求带的元数据（写作中） |
| 本课的提交 | `git log --reverse --oneline course/28-local-models..course/29-http-layer` |

kcodex 往外发的请求都从新包 `httpclient` 拿客户端：模型请求、云端配置、`-oss` 查本机服务、`debug` 命令。代理照 Codex 的变量规矩选：去 https 地址先看 `HTTPS_PROXY`，去 http 地址先看 `HTTP_PROXY`，没有就 `ALL_PROXY`；`NO_PROXY` 认名字（连子域）、IP、网段、`*`；大写先于小写，空白当没设；本机地址（`localhost`、`127.0.0.0/8`、`::1`）总是直连，这条照 Go。代理地址写错，开跑前就报错，说是哪个变量。公司的代理要拆开 HTTPS 时，把它的 CA 写进一个 PEM 文件，交给 `KCODEX_CA_CERTIFICATE`，加在系统的证书上；`SSL_CERT_FILE` 照 OpenSSL、curl 的意思，换掉系统的证书，kcodex 自己读，在哪个系统上都一样。证书文件坏了不启动；服务器的证书不认时不重试，报错说信的是哪些、该设哪个变量。代理连不上算断网，等网络回来。模型请求不跟重定向，报跳到哪。

- `httpclient`（新包）：`ProxyFromEnv`、`Proxy.Route`（走哪个代理、为什么）、`Redact`（遮代理的密码）；`TrustFromEnv`（PEM 里的 `TRUSTED CERTIFICATE` 只取证书，CRL、私钥跳过）、`Untrusted`；`New`、`Factory.Client(Options)`：同一个 `Factory` 的客户端共用一个 Transport，连接复用。包里不读进程的环境变量，由调用方给。
- `httpclient/proxytest`（新包）：本机端口上的假代理，记下每个 CONNECT 和请求（带密钥的头遮掉），能要代理密码，能拆 HTTPS；现造 CA、签证书、起本机的 TLS 服务器。测试只连本机。
- `model`：证书不认算 Fatal；经代理拨号失败（`proxyconnect`）算断网，代理回 407 不算。
- `codexapi`：模型请求不跟重定向，不管调用方给的是哪个客户端；没有错误码的报错不再多一个空格。
- `kcodex`：`Config.HTTPClient`，库不读环境变量，要这套规矩就用 `httpclient.New` 建了传进来。
- `cmd/kcodex`：新命令 `kcodex debug http [URL]...`：设了哪些代理变量、信哪些证书、每个地址走哪条路，什么都不发。
- 旧测试没改，没加新的第三方依赖。

```bash
make test
go test -run 'Proxy|Trust|Factory|Untrusted|Redirect|Classify' -v ./httpclient/... ./model ./codexapi ./cmd/kcodex
HTTPS_PROXY=http://proxy.corp.example:3128 NO_PROXY=.corp.example go run ./cmd/kcodex debug http
```

## 环境

- Go 1.25 或更新版本。
- 可选：[golangci-lint](https://golangci-lint.run/) v2。装了的话，本地可以跑 `golangci-lint run ./...`。

## 声明

kcodex 是用于学习的独立重写，不是 OpenAI 的官方项目，和 OpenAI 也没有关联。它的设计参照 OpenAI Codex（Apache-2.0 许可），详见 [NOTICE](NOTICE)。

本仓库没有附开源许可证，保留所有权利。欢迎阅读，也欢迎 fork 来学习；如果要转载或使用代码，请先通过知识星球联系作者。
