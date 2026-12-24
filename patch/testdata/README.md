# 出处

`scenarios/` 里的 25 个用例原样取自 OpenAI Codex 的 rust-v0.172.0：

<https://github.com/openai/codex/tree/rust-v0.172.0/codex-rs/apply-patch/tests/fixtures/scenarios>

每个文件夹是一个用例：`input/` 是打补丁之前的文件，`patch.txt` 是补丁，`expected/` 是打完以后该有的样子。Codex 在说明里写，这批用例就是为了「easily portable to other languages or platforms」。

kernel-codex 没有改动这些文件的内容，只拿来做测试数据（`patch` 包的测试照着跑）。有一个用例 kcodex 有意和 Codex 不一样：`015_failure_after_partial_success_leaves_changes`，测试里写了原因。

## 许可

OpenAI Codex 以 Apache License 2.0 发布，Copyright 2025 OpenAI：

- Codex 的许可证：<https://github.com/openai/codex/blob/rust-v0.172.0/LICENSE>
- Codex 的 NOTICE：<https://github.com/openai/codex/blob/rust-v0.172.0/NOTICE>
- Apache License 2.0 全文：<https://www.apache.org/licenses/LICENSE-2.0>

`scenarios/` 里的文件按 Apache License 2.0 使用。kernel-codex 其余的代码不在这个许可之下，见仓库根目录的 README 和 NOTICE。
