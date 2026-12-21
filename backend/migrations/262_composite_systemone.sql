-- Keep existing routes unchanged. TypeSafe is only valid on the native endpoint.
SET LOCAL lock_timeout = '3s';
ALTER TABLE composite_model_routes
    DROP CONSTRAINT IF EXISTS composite_model_routes_endpoint_check,
    DROP CONSTRAINT IF EXISTS composite_model_routes_target_platform_check,
    ADD CONSTRAINT composite_model_routes_endpoint_check
        CHECK (endpoint IN ('any','messages','count_tokens','responses','chat_completions',
                            'embeddings','images','videos','voice','search','gemini','systemone')),
    ADD CONSTRAINT composite_model_routes_target_platform_check CHECK (
        (endpoint = 'systemone' AND target_platform IN ('typesafe','ollama_cloud'))
        OR (endpoint <> 'systemone' AND target_platform IN (
            'anthropic','openai','gemini','antigravity','grok','kimi','zhipu','deepseek',
            'minimax','opencode_go','command_code','cline','ollama_cloud'))
    );
