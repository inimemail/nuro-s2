# v0.2.32-nuro.1 → v0.2.33 手工升级方案

## 当前基线

- 检查时分支为 `main`，HEAD 为 `d908ea0a7e3f1ccfcc10b72997d3dcc97a525f5d`，工作区干净。
- 版本标记为 `0.2.32-nuro.1`，位于 `backend/cmd/server/VERSION` 和 `frontend/package.json`。
- 仅配置二开仓库 `origin`，没有官方 upstream remote。
- 上游对照在 `/tmp` 临时目录完成，没有污染本工作区。对照标签为 `v0.2.32` 和 `v0.2.33`，发布提交为 `efc24fdc0bc22376cb0c5652960c4637269155b9`。
- 两标签间是一个发布提交，修改 328 个文件，新增 59 个文件、修改 269 个文件、删除 0 个文件。总变化约 23,978 行新增、1,620 行删除。Go module 与 Rust Cargo 依赖没有变化。前端 Axios 范围升级到 `^1.21.0`，锁文件解析为 1.23.0，并加入 es-toolkit 安全 override，锁文件解析为 1.54.0。
- 上述为升级前基线记录。下方实施状态和测试结果按本次工作区实际更新。

## 上游改动归类

| 类别 | 主要内容 | 处理决定 |
| --- | --- | --- |
| 必须同步或适配 | 密码重置 URL 来源约束；Gemini 3+ 原生 Search grounding 计费；Claude signed thinking 与 `reasoning_details` 传递；首个真实输出前切号上限、流式读取错误切号和 usage limit；聊天音频输入转换；Antigravity gzip/元数据；管理端统计和支付金额边界修复 | 逐项移植，先补回归测试。不得直接覆盖本地文件 |
| 建议借鉴 | Alpha Search 用户级有限并发队列；usage 呈现与多平台统计边缘情况的测试；大整数输入归一化 | 仅在参数、容量上限与错误语义明确后实现。限流必须放在用户/账号并发及余额预留之前，使用有界等待与有界排队 |
| 已有本地实现更强 | 8K 图片 usage 约束：本地 migration 263 已覆盖，且保留视频/video_count 例外；现有 Anthropic/OpenAI 隔离、缓存策略、调度和 Edge 资源管理 | 不同步上游 migration 254，也不回退本地约束 |
| 与二开冲突、需要适配 | OpenAI 调度、原始 Chat 转发、WS passthrough、Claude/Responses 事件链、usage 处理、账号切换、请求过滤重试 | 只能在非冻结边界做窄适配。禁止合并上游整文件或扩大重放范围 |
| 不同步 | 发布说明图片、纯文案/格式变动、没有二开实际需求的重构 | 不带入本地 |

## 必须同步项目与实施方式

### 1. 密码重置链接来源保护

增加独立的 `frontend_url_allowlist` 设置。重置链接只允许请求 `Origin` 与管理员配置的 scheme、host、规范化 port 精确匹配时选择白名单 URL；其他来源一律回退到已配置的 `frontend_url`。绝不把未验证的 Origin 直接放进邮件链接。默认 URL 与白名单 URL 都要拒绝 userinfo、query、fragment、通配符 host 和非 HTTP(S) scheme。配置应支持 DB 设置优先、配置文件回退、管理员页面校验、审计记录和中英文说明。

重点文件为 `backend/internal/config/config.go`、`backend/internal/service/setting_parse.go`、`setting_public.go`、`setting_update.go`、`settings_view.go`、`backend/internal/handler/auth_handler.go`、admin setting DTO/handler 和设置页 API/UI。为避免误改应急登录流程，只替换忘记密码生成链接处的 URL 解析，不改登录、OAuth redirect 或 CORS 来源决策。

### 2. Gemini 原生 Search 计费

当前实现已观察 grounding query，但 `geminiNanoSearchCount` 限定 Nano Banana 3，且只统计单个候选路径。将查询去重集合按单个响应生命周期维护，覆盖 Gemini 3+ 原生 `candidates[].groundingMetadata.webSearchQueries` 和已有的 Responses/Interactions schema。以实际返回 query 计数，不按请求声明的 search 工具计数。收费只使用 Gemini 分组已配置的 Search 单价和现有 multiplier，价格缺失时保持零附加费用；保留 Nano Banana 既有语义和现有 web-search per-call 字段，不混用两个价格模型。

重点文件为 `gemini_response_signal.go`、`gemini_*_compat_service.go`、`gateway_service.go` 的搜索费用汇总，以及相应测试。内部 provider usage 与下游响应保持原样，不改缓存、首 Token 或调度。

### 3. Claude / Anthropic reasoning 兼容

只补充 signed thinking 和 `reasoning_details` 在 Anthropic、Responses、Chat 转换及 SSE usage 路径中的协议字段保留、合法顺序和类型校验。未知签名数据不得重造或跨账号拼接。已有 Anthropic 强隔离文件冻结，因此不能通过修改隔离实现来绕过转换限制。无效/未知结构必须保留安全的原有 fallback。

### 4. OpenAI 流式故障处理的窄适配

将首个真实输出前的可安全错误分类、stream read failover、usage limit、首输出超时 switch limit 作为请求级有限状态处理。与现有 execution state/attempt identity 交叉校验，只有能够证明未产生未知执行副作用且尚无真实下游输出时才可换号。请求体已发送后的未知状态不得重放；真实 reasoning、正文或工具增量输出后不得跨账号拼接。默认 retry 次数和预算不得增加。

严格保留原生 Chat 转发、账号 scheduler、WS adapter 和 raw gateway 冻结范围。任何必要的适配需在调用方或新 helper 处理，并对 Edge 和 Go 路径分别验证。

### 5. 其他协议及业务修复

- Chat 音频输入只对受支持的输入 schema 转换，拒绝畸形/未知 envelope，保留现有音频模型计费和媒体路径。
- Antigravity gzip 仅对允许的 host/path 启用，并覆盖 metadata、stream 和非 stream 请求；不得改变其他平台 body。
- 付款恢复、退款和大金额整数解析需要边界、幂等与并发测试，金额转换继续使用精确 decimal/integer 语义。
- refusal 风控次数必须区分普通安全拒绝、空完成流和传输错误，避免把供应商故障计为用户违规。
- 新增模型价格只逐条核对上游来源、有效时段、override 优先级和别名映射。不得整份覆盖本地价格目录。

## 不应同步的内容和保护区

- **不新增** `254_allow_8k_image_usage.sql`。本地 `263_usage_log_image_size_8k.sql` 已提供同类限制，并包含 video/video_count 例外。升级前后需核对迁移 checksum 和回滚兼容。
- 不改变 A/B/C/D 缓存创建/usage 语义、缓存命中优先、sticky、prompt cache key、24h retention、高用量 markup、真实 usage 与展示 usage 分离。
- 不改变 strict priority、健康调度两档、倍率 guard、Cell/escrow、租约 fencing、retry budget、execution-unknown、防止已发送请求重放、并发默认或部署菜单 2。
- 不改变视频、图片池、强隔离、OpenAI 媒体 profile、响应头超时边界、首 Token 真实统计、占位协议、Edge session resume、settlement/WAL 和工具续链。
- OpenAI `request_filtered` 跨 host retry 默认为关闭。若未来实施，必须只接受 HTTPS 精确 host 白名单、原始请求通过严格 replay-safe grammar、响应 body 为精确拒绝 envelope、无真实输出/continuation/工具/图像、操作员错误透传规则允许，并在换号后重新过完整 scheduler 和 slot/admission 校验。不得支持任意 host 或通用状态请求。

以下文件严禁覆盖或直接编辑：

`backend/internal/service/openai_prompt_cache_creation_optimization.go`、`openai_prompt_cache_creation_runtime.go`、`openai_prompt_cache_usage_presentation.go`、`openai_gateway_chat_completions_raw.go`、`openai_upstream_strong_isolation.go`、`anthropic_upstream_strong_isolation.go`、`backend/internal/handler/openai_edge_continuation.go`、`openai_edge_ingress.go`、`openai_edge_resume.go`、`openai_edge_rs.go`、`openai_edge_settlement.go`、`openai_edge_sse.go`、`backend/internal/service/openai_edge_rs.go`、`openai_first_token_placeholder_coordinator.go`、`http_upstream_profile.go`、`backend/internal/repository/http_upstream.go`、`edge-rs/src/main.rs`、`edge-rs/src/stream_session.rs`、`backend/internal/service/openai_account_scheduler.go`、`scheduler_snapshot_service.go`、`openai_stream_experience.go`、`openai_stream_experience_store.go`、`openai_stream_experience_policy.go`、`openai_ws_v2_passthrough_adapter.go`、`backend/internal/handler/openai_edge_turn_health.go`、`edge-rs/src/stream_experience.rs`、`deploy/OPENAI_STREAM_EXPERIENCE.md`。

## 数据迁移、依赖和部署

1. 先确认本地 migration 263 checksum 和 8K 图片/video 约束，再排除上游 migration 254。
2. 不存在 Go 或 Cargo module 变化。前端 Axios 与 es-toolkit 版本变化需要从上游 lockfile 手工对照本地 patches、override 和 lockfile 格式，再分别更新 package manifest/lockfile，执行安全审计和 build。
3. 配置新增项必须有安全默认值。跨 host 重试配置默认空列表/关闭。URL allowlist 默认空列表，回退到固定 `frontend_url`。
4. 不修改 HAProxy/Redis 容量、副本数、指标开放策略、deploy 菜单 2、Compose 和自动扩缩容的本地默认；只有证明某上游配置项与当前行为完全等价后才能手工同步。
5. 不在本地尝试线上部署或写入生产数据。源码验收和线上灰度验收分别记录。

## 调用链、风险与测试矩阵

| 项目 | 调用链/风险边界 | 必测项 |
| --- | --- | --- |
| 密码链接 | 忘记密码 handler → SettingService origin resolver → 白名单/固定默认 | 精确来源匹配、端口规范化、恶意 Origin、空/`null` Origin、userinfo/query/fragment、DB 缺值回退、不会反射 Origin |
| Gemini Search | native response/SSE/Interactions → 每响应 query 去重 → 现有 Gemini billing Search 价格 | 多 candidates、多帧累计、重复 query、Gemini 2 不误收、Gemini 3+ 按真实 query 收费、缺价格/零价格、取消/失败、缓存与媒体不误计 |
| Claude reasoning | Anthropic/Responses/Chat converter → reasoning_details/signed thinking passthrough | 签名和 block 顺序、未知类型、流式/非流式一致、tool 连续性、强隔离不变 |
| OpenAI 流式 failover | handler → gateway failure classifier → attempt/lease → scheduler 重新候选 | 预发送失败、明确拒绝、未知执行状态、首真实输出前/后、usage limit、同连接终态、retry budget 不增加、WS/Edge 语义一致 |
| 请求过滤跨 host | native Responses 专用 opt-in 路径 | 默认关闭、精确 host、HTTPS、无状态副作用、request/body grammar、透传规则、host变化重校验、无 URL/凭证泄漏 |
| 音频 | Chat audio input converter → native provider request → usage | schema/type、畸形输入拒绝、文本模型不变、音频计费、媒体 profile 和缓存策略不变 |
| Antigravity | account host/path → gzip request + response metadata | 仅 allowlisted host、压缩解码上限、SSE、错误 body、代理与其他平台不变 |
| 图片/价格 | 模型别名 → 计价模型 → usage | 8K 约束、video 例外、价格覆盖优先级、大整数、无意外乘数、旧数据迁移 |
| UI/settings | API DTO → 保存/回读 → Vue 表单/i18n | 部分字段更新、校验提示、窄屏、保存回显、无视觉回归、typecheck/build |

所有 Go/Rust/前端测试都要分清失败是否由环境服务不可用造成。建议验收顺序为：定向测试 → Go 全量测试和 race → 前端单测/typecheck/build → Rust check/test → migration/schema integration → 本地协议回归 → shadow/canary。Canary 至少监测真实 TTFT、首输出前切号、请求失败、重复上游执行、usage/billing 差异、搜索费用、媒体请求和视频成功率。任一真实 usage/billing 漂移、跨账号拼接、已发送请求重复执行或视频能力回归立即回滚。

## 实施状态

本次工作区已落地并有代码覆盖的项目：

- Gemini grounding query 覆盖 Gemini 3+，跨 candidates 与 SSE 帧去重；Nano Banana 3 原计价路径保持。账号切换时清理请求级 query 集合。
- Alpha Search 新增每 Go 副本、每用户的有界并发等待。默认 3 并发、15 秒等待，等待发生在用户/账号槽位与余额预留前。满队列或超时回 429。它不是跨副本共享配额，调整配置需重启 Go。
- 密码重置 URL allowlist 支持 config/DB/admin UI，来源按规范化 scheme/host/port 精确匹配；不匹配回退到固定 Frontend URL。新增对固定 fallback 和 allowlist 的 URL 校验，拦截 userinfo、query、fragment、通配符 host 与非 HTTP(S)。
- 支付金额比较改为 decimal 精确差值判定，并将 provider 已确认付款但本地履约失败单独标记为 `paid_unfulfilled`，避免把它记为成功恢复。新增非有限金额和退款超额判断测试。
- 手工合并上游新增的 3 个 Gemini 价格条目，保留本地其他价格目录；更新清单 snapshot 测试。
- 前端 Axios 升到 `^1.21.0`，添加 es-toolkit 安全 override，pnpm lock 解析为 axios 1.23.0、es-toolkit 1.54.0。`pnpm audit --prod` 未发现漏洞。
- Antigravity streamGenerateContent 仅在 HTTPS 精确 Google 上游主机、精确 v1internal stream 路径下 gzip，其他主机、非流式请求和相似域名保持原始 body。
- Chat `input_audio` 仅在 Gemini Chat 兼容入口接受，校验 user role、去重字段、支持格式和严格 base64 后转为 data URI/file input。普通 OpenAI Chat→Responses 路径明确拒绝此 schema，避免静默丢音频或跨平台误转换。
- Claude signed thinking 已在 Anthropic Chat 与 Responses 转换中补上 account/model/item-bound 往返。Chat 的 `reasoning_details` 使用账号和模型 scope 派生的 AES-GCM 封装，避免 detail 字段额外暴露本地 HMAC envelope；跨账号、模型或 item ID 不匹配时丢弃 detail，保留既有 summary/reasoning 输出。普通非 Anthropic 转换默认不输出 detail。
- OpenAI stream `usage_limit_reached` 只按明确 error type/code 识别为 429，并进入已有 failover loop。请求体发出后的 read error、timeout、异常 5xx 仍标记 execution unknown 并阻止跨账号重放；没有增加 retry budget，也没有修改 scheduler、Raw Chat、Edge、Rust 或 WS 冻结文件。
- 未增加上游 migration 254。保留本地 migration 263 及其 video/video_count 例外。迁移 263 checksum 为 `68f97c2113379091657efc9a251ce5e90ff9cf6c54b733b960e8b91bc180a266`。
- 所有列出的冻结文件仍未改动。未触碰 Go/Rust Edge、视频链路、缓存策略、调度、强隔离、WS passthrough、结算/continuation 等保护范围。

源码方案中列出的升级项目已完成。跨 host retry 继续按本方案默认关闭、不引入。无供应商凭证的线上灰度/canary 未执行，因此这次完成的是源码集成和本地验证，不代表已验证线上供应商行为。

## 本次测试记录

- 前端 `SettingsView.spec.ts` 31 项通过，`pnpm run typecheck` 通过，`pnpm run build` 通过。构建输出仍有既存的动态/静态导入与 Browserslist 数据过旧警告。
- `pnpm audit --prod` 未发现已知漏洞。
- 已通过定向 Go 测试：config、service 的 URL/payment/Alpha Search/Gemini 用例、apicompat 包，以及 `go test -tags=unit ./internal/pkg/antigravity -run 'TestNewAPIRequestWithURL'`。
- 新增 Claude Chat signed thinking 的加密封装、scope/item 绑定、同账号往返、错误 scope 拒绝和流式完成事件测试；新增 OpenAI usage-limit 明确 429 与 message-only 不误判测试。`go test ./...` 全量通过。
- 最后复验 `go test -race ./internal/pkg/apicompat` 与 `go vet ./...` 通过。
- 已通过 unit-tag 定向 Antigravity 测试：管理员 prompt 与签名修复重试均能检查解压后的语义 body。
- Rust `cargo test --locked` 256 项通过。没有 Rust 源文件改动。
- 此前已通过 `go build ./...`、Alpha Search limiter race 定向测试和完整 `go test -tags=unit ./internal/service`。测试 recorder 只在 Antigravity 断言中解压 gzip，OpenAI Codex gzip 测试仍检查原始压缩字节。尚未跑 Go race 全量或生产 canary。

源码版本标记已更新为 `0.2.33-nuro.1`。代码和本地 Go 测试已完成，部署前仍需由你按现有流程发布；供应商线上灰度/canary 未执行，不能据此声称线上行为已验收。

## 附录：上游 v0.2.32..v0.2.33 完整文件清单

以下为隔离临时 clone 生成的 `git diff --name-status` 原始路径清单。`M` 为修改，`A` 为新增，没有删除项。

```text
M	README.md
M	README_CN.md
M	README_JA.md
A	assets/partners/logos/apione.png
A	assets/partners/logos/modelgo-dark.svg
A	assets/partners/logos/modelgo.svg
M	backend/cmd/server/VERSION
M	backend/internal/config/config.go
M	backend/internal/config/config_test.go
A	backend/internal/handler/admin/custom_admin_key_claude_reset_test.go
M	backend/internal/handler/admin/custom_admin_key_statistics.go
M	backend/internal/handler/admin/setting_handler.go
M	backend/internal/handler/admin/setting_handler_audit.go
A	backend/internal/handler/admin/setting_handler_frontend_url_allowlist_test.go
M	backend/internal/handler/admin/setting_handler_update.go
A	backend/internal/handler/alpha_search_limiter.go
A	backend/internal/handler/alpha_search_limiter_test.go
A	backend/internal/handler/auth_forgot_password_test.go
M	backend/internal/handler/auth_handler.go
M	backend/internal/handler/composite_platform.go
M	backend/internal/handler/composite_platform_pool_test.go
M	backend/internal/handler/composite_platform_test.go
M	backend/internal/handler/composite_pool_attempt_policy.go
A	backend/internal/handler/composite_pool_cn_reasoning_policy_test.go
M	backend/internal/handler/content_moderation_account_gate_test.go
M	backend/internal/handler/dto/mappers.go
M	backend/internal/handler/dto/mappers_usage_test.go
M	backend/internal/handler/dto/settings.go
M	backend/internal/handler/gateway_claude_safeguard.go
M	backend/internal/handler/gateway_claude_safeguard_test.go
M	backend/internal/handler/gateway_compat_effort_policy_test.go
M	backend/internal/handler/gateway_compat_stream_usage_test.go
M	backend/internal/handler/gateway_handler.go
M	backend/internal/handler/gateway_handler_chat_completions.go
M	backend/internal/handler/gateway_handler_error_fallback_test.go
M	backend/internal/handler/gateway_handler_responses.go
M	backend/internal/handler/gateway_helper.go
M	backend/internal/handler/gateway_models_test.go
A	backend/internal/handler/gateway_openai_queue_ping_test.go
M	backend/internal/handler/gemini_v1beta_handler.go
A	backend/internal/handler/gemini_v1beta_signature_test.go
M	backend/internal/handler/grok_media.go
M	backend/internal/handler/messages_effort_policy_test.go
M	backend/internal/handler/openai_alpha_search.go
M	backend/internal/handler/openai_alpha_search_test.go
A	backend/internal/handler/openai_chat_audio_validation_test.go
M	backend/internal/handler/openai_chat_completions.go
A	backend/internal/handler/openai_chat_completions_reasoning_policy_test.go
A	backend/internal/handler/openai_chat_keepalive_failover_test.go
A	backend/internal/handler/openai_chat_stream_read_failover_test.go
A	backend/internal/handler/openai_gateway_first_output_switch_limit_test.go
M	backend/internal/handler/openai_gateway_first_output_timeout_test.go
M	backend/internal/handler/openai_gateway_handler.go
M	backend/internal/handler/openai_gateway_messages_pre_content_failover_test.go
M	backend/internal/handler/openai_images.go
M	backend/internal/handler/openai_images_safety_test.go
A	backend/internal/handler/openai_request_filtered_test.go
A	backend/internal/handler/openai_sticky_preserve_test.go
A	backend/internal/handler/openai_stream_usage_limit_failover_test.go
M	backend/internal/handler/ops_error_logger.go
M	backend/internal/handler/ops_error_logger_test.go
M	backend/internal/handler/payment_handler.go
M	backend/internal/handler/payment_handler_resume_test.go
M	backend/internal/handler/stream_error_event.go
M	backend/internal/handler/stream_error_event_test.go
M	backend/internal/handler/user_msg_queue_helper.go
M	backend/internal/pkg/adminaccess/catalog.go
M	backend/internal/pkg/adminaccess/catalog_statistics_test.go
M	backend/internal/pkg/antigravity/client.go
M	backend/internal/pkg/antigravity/client_test.go
M	backend/internal/pkg/antigravity/oauth.go
M	backend/internal/pkg/antigravity/oauth_test.go
M	backend/internal/pkg/antigravity/stream_transformer.go
M	backend/internal/pkg/apicompat/anthropic_responses_test.go
M	backend/internal/pkg/apicompat/anthropic_to_responses_response.go
A	backend/internal/pkg/apicompat/chat_input_audio.go
A	backend/internal/pkg/apicompat/chat_input_audio_test.go
A	backend/internal/pkg/apicompat/chatcompletions_reasoning_details_test.go
M	backend/internal/pkg/apicompat/chatcompletions_to_responses.go
M	backend/internal/pkg/apicompat/responses_reasoning.go
M	backend/internal/pkg/apicompat/responses_reasoning_content_test.go
M	backend/internal/pkg/apicompat/responses_to_anthropic.go
A	backend/internal/pkg/apicompat/responses_to_anthropic_refusal_test.go
M	backend/internal/pkg/apicompat/responses_to_anthropic_request.go
M	backend/internal/pkg/apicompat/responses_to_chatcompletions.go
M	backend/internal/pkg/apicompat/streaming_stop_reason_test.go
M	backend/internal/pkg/apicompat/types.go
M	backend/internal/pkg/requestmodel/conflict.go
M	backend/internal/pkg/requestmodel/conflict_test.go
M	backend/internal/repository/account_repo.go
M	backend/internal/repository/channel_monitor_v2_aggregation.go
M	backend/internal/repository/channel_monitor_v2_repo_test.go
M	backend/internal/repository/content_moderation_repo.go
M	backend/internal/repository/content_moderation_repo_test.go
M	backend/internal/repository/integration_harness_test.go
M	backend/internal/repository/migrations_schema_integration_test.go
M	backend/internal/server/api_contract_test.go
M	backend/internal/server/routes/auth_rate_limit_integration_test.go
A	backend/internal/server/routes/custom_admin_key_claude_reset_test.go
M	backend/internal/server/routes/gateway_composite_pool_policy_test.go
M	backend/internal/service/account_scheduling_threshold_eval.go
M	backend/internal/service/account_scheduling_threshold_eval_test.go
M	backend/internal/service/account_usage_service.go
M	backend/internal/service/account_usage_service_test.go
M	backend/internal/service/admin_group.go
M	backend/internal/service/admin_service_composite_group_test.go
A	backend/internal/service/anthropic_ping_first_token_test.go
A	backend/internal/service/antigravity_compat_model_mapping_boundary_test.go
M	backend/internal/service/antigravity_gateway_compat.go
M	backend/internal/service/antigravity_gateway_compat_stream.go
M	backend/internal/service/antigravity_gateway_compat_test.go
M	backend/internal/service/antigravity_gateway_gemini.go
A	backend/internal/service/antigravity_gateway_gemini_function_call_id_test.go
A	backend/internal/service/antigravity_gateway_gemini_signature_test.go
M	backend/internal/service/antigravity_gateway_service_test.go
M	backend/internal/service/antigravity_gateway_streaming.go
M	backend/internal/service/antigravity_gateway_upstream.go
M	backend/internal/service/antigravity_gemini_thinking_variant.go
M	backend/internal/service/antigravity_gemini_thinking_variant_test.go
M	backend/internal/service/antigravity_smart_retry_test.go
A	backend/internal/service/antigravity_stream_usage_regression_test.go
M	backend/internal/service/bedrock_stream.go
M	backend/internal/service/billing_service.go
M	backend/internal/service/channel_monitor_checker.go
M	backend/internal/service/channel_monitor_endpoint_test.go
M	backend/internal/service/channel_monitor_v2_error_taxonomy.go
M	backend/internal/service/channel_monitor_v2_test.go
A	backend/internal/service/chat_completions_history_reasoning_test.go
A	backend/internal/service/chat_completions_keepalive_errors_test.go
A	backend/internal/service/chat_input_audio.go
A	backend/internal/service/chat_input_audio_test.go
M	backend/internal/service/claude_code_validator.go
M	backend/internal/service/claude_code_validator_test.go
M	backend/internal/service/claude_reset_credits.go
M	backend/internal/service/claude_safeguard.go
M	backend/internal/service/claude_safeguard_audit_test.go
M	backend/internal/service/composite_pool_attempt_policy_test.go
M	backend/internal/service/content_moderation.go
M	backend/internal/service/content_moderation_image_safety_test.go
M	backend/internal/service/content_moderation_input.go
M	backend/internal/service/content_moderation_input_test.go
M	backend/internal/service/content_moderation_openai_safety.go
M	backend/internal/service/content_moderation_test.go
A	backend/internal/service/custom_admin_key_claude_reset_test.go
M	backend/internal/service/domain_constants.go
M	backend/internal/service/gateway_anthropic_passthrough.go
M	backend/internal/service/gateway_count_tokens.go
A	backend/internal/service/gateway_count_tokens_upstream_error_test.go
M	backend/internal/service/gateway_forward.go
M	backend/internal/service/gateway_forward_as_chat_completions.go
A	backend/internal/service/gateway_forward_as_chat_completions_reasoning_details_test.go
M	backend/internal/service/gateway_forward_as_responses.go
A	backend/internal/service/gateway_large_integer_test.go
M	backend/internal/service/gateway_request.go
M	backend/internal/service/gateway_request_test.go
M	backend/internal/service/gateway_rotated_token_test.go
M	backend/internal/service/gateway_service.go
M	backend/internal/service/gateway_tool_rewrite.go
M	backend/internal/service/gateway_tool_rewrite_test.go
M	backend/internal/service/gateway_upstream_request.go
M	backend/internal/service/gateway_upstream_response.go
M	backend/internal/service/gateway_upstream_response_sse_test.go
M	backend/internal/service/gateway_upstream_transport_error.go
M	backend/internal/service/gateway_upstream_transport_error_test.go
M	backend/internal/service/gateway_usage_billing.go
M	backend/internal/service/gateway_websearch_block_filter.go
M	backend/internal/service/gemini_chat_completions_compat_service.go
M	backend/internal/service/gemini_compat_thinking.go
M	backend/internal/service/gemini_image_output_accounting_test.go
M	backend/internal/service/gemini_messages_compat_service.go
M	backend/internal/service/gemini_messages_compat_service_test.go
M	backend/internal/service/gemini_messages_tool_schema_test.go
A	backend/internal/service/gemini_native_grounding.go
A	backend/internal/service/gemini_native_grounding_billing_test.go
M	backend/internal/service/gemini_native_signature_cleaner.go
M	backend/internal/service/gemini_native_signature_cleaner_test.go
A	backend/internal/service/gemini_offline_pricing_test.go
M	backend/internal/service/gemini_sse_line_limit_test.go
M	backend/internal/service/gemini_upstream_transport_error.go
M	backend/internal/service/gemini_upstream_transport_error_test.go
M	backend/internal/service/grok_response_model_audit_test.go
M	backend/internal/service/image_output_accounting.go
M	backend/internal/service/image_output_accounting_test.go
A	backend/internal/service/openai_account_bound_history.go
A	backend/internal/service/openai_account_bound_history_test.go
M	backend/internal/service/openai_account_runtime_block_fastpath.go
M	backend/internal/service/openai_account_runtime_block_fastpath_test.go
M	backend/internal/service/openai_account_scheduler.go
M	backend/internal/service/openai_apikey_responses_probe.go
M	backend/internal/service/openai_apikey_responses_probe_test.go
M	backend/internal/service/openai_codex_identity_test.go
M	backend/internal/service/openai_codex_model_metadata.go
M	backend/internal/service/openai_codex_model_metadata_test.go
M	backend/internal/service/openai_compact_stream_bridge.go
M	backend/internal/service/openai_encrypted_content_lineage.go
M	backend/internal/service/openai_encrypted_content_lineage_test.go
M	backend/internal/service/openai_first_output_timeout.go
M	backend/internal/service/openai_first_output_timeout_test.go
M	backend/internal/service/openai_gateway_buffered_hosted_items.go
M	backend/internal/service/openai_gateway_buffered_hosted_items_test.go
M	backend/internal/service/openai_gateway_buffered_stream_parity_test.go
M	backend/internal/service/openai_gateway_chat_completions.go
M	backend/internal/service/openai_gateway_chat_completions_anthropic_native.go
M	backend/internal/service/openai_gateway_chat_completions_raw.go
M	backend/internal/service/openai_gateway_chat_completions_raw_test.go
M	backend/internal/service/openai_gateway_compat_buffered_read_failover_test.go
M	backend/internal/service/openai_gateway_converted_reasoning_pricing_test.go
M	backend/internal/service/openai_gateway_forward.go
M	backend/internal/service/openai_gateway_grok.go
M	backend/internal/service/openai_gateway_grok_cache.go
M	backend/internal/service/openai_gateway_grok_chat_bridge.go
M	backend/internal/service/openai_gateway_grok_compact.go
A	backend/internal/service/openai_gateway_grok_compact_test.go
M	backend/internal/service/openai_gateway_messages.go
M	backend/internal/service/openai_gateway_messages_anthropic_native.go
M	backend/internal/service/openai_gateway_messages_anthropic_native_test.go
M	backend/internal/service/openai_gateway_messages_chat_fallback.go
A	backend/internal/service/openai_gateway_messages_cn_policy_test.go
M	backend/internal/service/openai_gateway_messages_pre_content_test.go
M	backend/internal/service/openai_gateway_passthrough.go
M	backend/internal/service/openai_gateway_request_body.go
M	backend/internal/service/openai_gateway_request_body_reasoning_test.go
M	backend/internal/service/openai_gateway_response_handling.go
M	backend/internal/service/openai_gateway_responses_anthropic_native.go
M	backend/internal/service/openai_gateway_responses_chat_fallback.go
M	backend/internal/service/openai_gateway_responses_chat_fallback_test.go
M	backend/internal/service/openai_gateway_scheduling.go
M	backend/internal/service/openai_gateway_service.go
M	backend/internal/service/openai_gateway_service_hotpath_test.go
A	backend/internal/service/openai_gateway_stream_failed_message_test.go
M	backend/internal/service/openai_gateway_upstream_errors.go
M	backend/internal/service/openai_gateway_usage.go
A	backend/internal/service/openai_gateway_zero_image_billing_test.go
M	backend/internal/service/openai_opencode_session.go
M	backend/internal/service/openai_opencode_session_test.go
M	backend/internal/service/openai_reasoning_effort_policy.go
M	backend/internal/service/openai_reasoning_effort_policy_test.go
A	backend/internal/service/openai_request_filtered.go
A	backend/internal/service/openai_request_filtered_test.go
M	backend/internal/service/openai_responses_ingress_compat.go
M	backend/internal/service/openai_responses_rejected_field_retry_test.go
A	backend/internal/service/openai_sticky_unsupported_model_test.go
M	backend/internal/service/openai_stream_read_error.go
A	backend/internal/service/openai_stream_read_failover_test.go
A	backend/internal/service/openai_stream_usage_limit_test.go
M	backend/internal/service/openai_upstream_client_error.go
M	backend/internal/service/openai_upstream_transport_error.go
M	backend/internal/service/openai_upstream_transport_error_handle_test.go
M	backend/internal/service/openai_ws_forwarder_ingress.go
M	backend/internal/service/openai_ws_forwarder_ingress_execution_scope_test.go
M	backend/internal/service/openai_ws_forwarder_v2.go
M	backend/internal/service/openai_ws_http_bridge.go
M	backend/internal/service/openai_ws_http_bridge_history.go
M	backend/internal/service/openai_ws_http_bridge_history_test.go
M	backend/internal/service/openai_ws_http_bridge_test.go
M	backend/internal/service/openai_ws_state_store.go
M	backend/internal/service/openai_ws_v2_passthrough_adapter.go
M	backend/internal/service/openai_ws_v2_passthrough_adapter_effort_test.go
M	backend/internal/service/payment_amounts.go
M	backend/internal/service/payment_fulfillment.go
M	backend/internal/service/payment_fulfillment_test.go
M	backend/internal/service/payment_order_lifecycle.go
M	backend/internal/service/payment_order_lifecycle_test.go
M	backend/internal/service/payment_refund.go
M	backend/internal/service/payment_resume_lookup.go
A	backend/internal/service/pricing_catalog_alias_test.go
M	backend/internal/service/pricing_service.go
M	backend/internal/service/ratelimit_fable_recovery_test.go
M	backend/internal/service/ratelimit_service.go
M	backend/internal/service/ratelimit_service_scheduling_threshold_test.go
M	backend/internal/service/setting_parse.go
M	backend/internal/service/setting_public.go
A	backend/internal/service/setting_service_frontend_url_test.go
M	backend/internal/service/setting_update.go
M	backend/internal/service/settings_view.go
A	backend/internal/service/testdata/background_state_system_prompt.txt
M	backend/internal/service/token_refresh_pool_health_test.go
M	backend/internal/service/upstream_models.go
M	backend/internal/service/upstream_models_test.go
M	backend/internal/service/vertex_service_account.go
A	backend/migrations/254_allow_8k_image_usage.sql
M	backend/resources/model-pricing/model_prices_and_context_window.json
M	deploy/config.example.yaml
M	docs/admin-api-keys.md
M	frontend/package.json
M	frontend/pnpm-lock.yaml
M	frontend/src/__tests__/integration/usage-reasoning-effort.spec.ts
M	frontend/src/api/admin/settings.ts
M	frontend/src/components/account/AccountUsageCell.vue
M	frontend/src/components/account/BulkEditAccountModal.vue
M	frontend/src/components/account/CreateAccountModal.vue
M	frontend/src/components/account/EditAccountModal.vue
M	frontend/src/components/account/__tests__/AccountUsageCell.spec.ts
M	frontend/src/components/account/__tests__/BulkEditAccountModal.spec.ts
M	frontend/src/components/admin/account/ReAuthAccountModal.vue
A	frontend/src/components/admin/account/__tests__/ReAuthAccountModal.google.spec.ts
M	frontend/src/components/admin/usage/UsageTable.vue
M	frontend/src/components/admin/usage/__tests__/UsageTable.spec.ts
M	frontend/src/i18n/locales/en/admin/accounts.ts
M	frontend/src/i18n/locales/en/admin/channels.ts
M	frontend/src/i18n/locales/en/admin/overview.ts
M	frontend/src/i18n/locales/en/admin/settings.ts
M	frontend/src/i18n/locales/en/adminAccessKeys.ts
M	frontend/src/i18n/locales/zh/admin/accounts.ts
M	frontend/src/i18n/locales/zh/admin/channels.ts
M	frontend/src/i18n/locales/zh/admin/overview.ts
M	frontend/src/i18n/locales/zh/admin/settings.ts
M	frontend/src/i18n/locales/zh/adminAccessKeys.ts
M	frontend/src/utils/__tests__/formatReasoningEffort.spec.ts
A	frontend/src/utils/__tests__/imageUsage.spec.ts
A	frontend/src/utils/__tests__/numberInput.spec.ts
M	frontend/src/utils/__tests__/rechargeBonus.spec.ts
M	frontend/src/utils/format.ts
M	frontend/src/utils/imageUsage.ts
A	frontend/src/utils/numberInput.ts
M	frontend/src/utils/rechargeBonus.ts
M	frontend/src/views/admin/AccountsView.vue
M	frontend/src/views/admin/GroupsView.vue
M	frontend/src/views/admin/RiskControlView.vue
M	frontend/src/views/admin/SettingsView.vue
M	frontend/src/views/admin/UsageView.vue
M	frontend/src/views/admin/__tests__/AccountsView.lite.spec.ts
M	frontend/src/views/admin/__tests__/AccountsView.selectAllResults.spec.ts
M	frontend/src/views/admin/__tests__/RiskControlView.spec.ts
M	frontend/src/views/admin/__tests__/SettingsView.spec.ts
M	frontend/src/views/admin/__tests__/UsageView.spec.ts
M	frontend/src/views/user/PaymentResultView.vue
M	frontend/src/views/user/__tests__/PaymentResultView.spec.ts
```
