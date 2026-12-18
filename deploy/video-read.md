# 0.2.30-nuro.1 的 Codex 视频理解

## 部署前

视频功能默认关闭。未配置私有对象存储时请保留关闭状态。Grok 视频生成和 Seedance 沿用各自的配置。升级脚本菜单 2 沿用原更新流程，更新前保留当前镜像标识、配置文件和数据库备份。

Go 启动迁移会创建 260 号迁移中的文件、租约和策略表。所有 Go 副本必须共用同一套 PostgreSQL、Redis、私有桶和 HMAC 密钥。使用部署环境的密钥管理设施注入下列变量。不要把值写入镜像或代码仓库。

| 变量 | 用途 |
| --- | --- |
| VIDEO_S3_BUCKET | 私有桶，禁止公共读写 |
| VIDEO_S3_ENDPOINT | S3 兼容服务的 HTTPS 地址。AWS 可使用默认地址 |
| VIDEO_S3_REGION | 桶所属区域 |
| VIDEO_S3_FORCE_PATH_STYLE | 需要路径寻址时设为 true |
| VIDEO_S3_ACCESS_KEY_ID、VIDEO_S3_SECRET_ACCESS_KEY | 仅授予桶检查与临时前缀的读、写、删除权限 |
| VIDEO_OWNER_HMAC_KEY | 至少 32 字节的高熵独立密钥。轮换前等待存量文件全部清理 |
| GATEWAY_CODEX_VIDEO_READ_BRIDGE_ENABLED | 初始默认 false。管理页面保存的数据库策略优先 |
| GATEWAY_NON_STREAM_CLIENT_DISCONNECT_TIMEOUT | Anthropic 非流式断连续跑秒数，默认 0，最大 120 |

为私有前缀 `private/codex-video/v1/` 配置一天的对象生命周期兜底。使用版本化桶时还需回收旧版本。单文件上限 32 MiB，multipart 路由总上限 33 MiB。外层代理需放行相应体积并允许 120 秒上传。不要记录 Authorization、API Key 或上传正文。HAProxy 无需会话亲和。Kubernetes 的 Go readiness 使用 /readyz，配置共享存储后会检查迁移表，管理页另行检查 S3 和 Redis。

## 验收

1. 先保持默认关闭。检查普通 Chat、Messages、Responses 的首 Token p50、p95、p99、Edge 活跃流、内存和错误率。记录升级前后同流量窗口数据。
2. 在管理设置检查共享存储，先为一个内部 OpenAI OAuth 直连账号开启。账号配置优先于渠道，渠道优先于全局。全局默认关闭仍允许显式覆盖。
3. 用同一用户与 API Key 向副本 A 的 /v1/files 上传 purpose 为 user_data 的 MP4。用副本 B 的非流式 /v1/responses 引用返回的文件 ID。确认用户消息含 input_text 与 execution 为 server 的 input_video_reference，工具为 execution 为 server 的 video_read。用另一把密钥应无法读或删。最后从任意副本 DELETE /v1/files/{id}。
4. 检查读取期间删除、15 分钟过期、审核拒绝、断流和重复请求。按每轮供应商 usage 核账。不得根据时长或帧数补估。检查审核记录中无视频原文。
5. 全局存储 128 MiB，每用户及单密钥 64 MiB，最多 8 个在途读取。每副本另有工作预算 128 MiB，上传缓冲、SDK 拷贝、解码器与普通流量需额外留足空间。检查 /metrics 中 sub2api_video_ 开头的活跃读取、工作内存、对象耗时、配额拒绝、存储错误及清理时间。对象耗时为最近一次样本。清理 worker 每 30 秒执行，每轮最多 32 条。
6. 扩大流量前在测试环境演练 DB、Redis、S3 故障、读写高峰和滚动重启。核对 HAProxy 队列、429 与 5xx、DB 连接和其他流量的首 Token 延迟。

## 暂停与回退

出现跨用户访问、漏扣、重复计费、清理积压或普通请求延迟回退时，先停用显式账号和渠道覆盖并关闭全局默认。保留至少一个带原配置的清理实例，待活动租约及文件数归零后再回退到保留的镜像与配置。迁移为增量建表，回退期间保留三张表，避免删除仍在使用的对象。切勿清空共享桶或其他业务前缀。
