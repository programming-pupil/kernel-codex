# models.json 的出处

`models.json` 是 kcodex 打包进程序的模型目录，由同目录的 `gen.go` 从 OpenAI Codex rust-v0.172.0 的模型目录生成：

<https://github.com/openai/codex/blob/rust-v0.172.0/codex-rs/models-manager/models.json>

生成时只做了一件事：每个模型只留 `Info` 读的字段，按 `Info` 的字段顺序写出。模型的个数和顺序、留下的每个字段的值，都和 Codex 的原文件一样，kernel-codex 没有改动；提示词这类没留的字段不在这里。重新生成：

```bash
go run gen.go -codex <codex-rs>/models-manager/models.json -o models.json
```

## 许可

OpenAI Codex 以 Apache License 2.0 发布，Copyright 2025 OpenAI：

- Codex 的许可证：<https://github.com/openai/codex/blob/rust-v0.172.0/LICENSE>
- Codex 的 NOTICE：<https://github.com/openai/codex/blob/rust-v0.172.0/NOTICE>
- Apache License 2.0 全文：<https://www.apache.org/licenses/LICENSE-2.0>

`models.json` 里取自 Codex 的内容按 Apache License 2.0 使用。kernel-codex 其余的代码不在这个许可之下，见仓库根目录的 README 和 NOTICE。
