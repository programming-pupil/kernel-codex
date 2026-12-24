# apply_patch.lark

The grammar of the patches the model writes for `apply_patch`, copied unchanged from OpenAI Codex, tag `rust-v0.172.0`:

https://github.com/openai/codex/blob/rust-v0.172.0/codex-rs/core/assets/tools/apply_patch.lark

Copyright 2025 OpenAI. Licensed under the [Apache License, Version 2.0](https://www.apache.org/licenses/LICENSE-2.0); see Codex's [LICENSE](https://github.com/openai/codex/blob/rust-v0.172.0/LICENSE) and [NOTICE](https://github.com/openai/codex/blob/rust-v0.172.0/NOTICE).

`tools/apply_patch.go` embeds it and sends it with every request, as the `format` of the custom tool `apply_patch`.
