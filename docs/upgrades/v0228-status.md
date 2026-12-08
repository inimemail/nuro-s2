# 0.2.28-nuro.1 能力与验收范围

| 能力 | 本地候选 |
| --- | --- |
| Codex zstd 请求压缩 | OpenAI OAuth 和 Setup Token 账号可在新建或编辑时开启。适用于 Go 转发到官方 Codex Responses 的文本 HTTP 请求，包括由 Go 处理的 WS 转 HTTP。默认关闭。 |
| OpenCode Go gzip 请求压缩 | 在 Go 配置中将 `opencode.ai` 加入 `gateway.upstream_gzip_request_hosts`，或设置 `GATEWAY_UPSTREAM_GZIP_REQUEST_HOSTS=opencode.ai`。仅覆盖官方 Responses 和 Messages 的 Go 发送入口。默认白名单为空。 |
| Ollama Cloud 编辑与计价 | 编辑页回填已经生效的模型范围。保存其他字段时保留继承方式。静态价卡只应用于 Ollama Cloud，动态目录按该平台的精确模型 ID 查价。 |
| Composite | 现有显式路由及模型前缀识别，支持新增 Ollama Cloud 路由目标。跨平台共享选号、模型归属声明、逐次尝试计费预留和跨族故障切换尚未接入。完整接入涉及冻结的 OpenAI 候选筛选和父响应绑定。 |
| Go WebSocket | Go 接管的连接使用有界上游消息限制缓存，并在 WS 转 HTTP 时校验本连接的父响应、清理窗口历史。 |
| Rust 原生 WebSocket | 消息上限协商、窗口切换和后续帧新增校验涉及冻结的原生接收循环。 |
| 简易模式分组隔离 | 分组 scope 需要贯穿冻结的调度快照、候选缓存及失效链路。本候选沿用现有共享模式。 |
| 菜单 2 | 用户撤回了逐副本排空、替换及持久回滚改动。`deploy-nuro.sh` 与升级前基线一致。 |

压缩在 Go 送出前应用于 16 KiB 至 4 MiB 的可重建 JSON，要求体积至少缩小 10%。本地测试核对解压字节、Content-Length、发送状态、取消、关闭态及 429 返回。真实供应商兼容性、缓存命中及生产性能与灰度仍需实测。

Go Responses 的 OpenCode Go 与 Anthropic 协议早期分流只读取模型字段。在约 40 KB、缺少 `prompt_cache_key` 的本地合成样本中，单字段提取约 63 ns，原三字段读取约 14 µs。结果只反映字段提取。
