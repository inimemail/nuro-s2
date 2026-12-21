SET LOCAL lock_timeout = '3s';
ALTER TABLE groups ADD COLUMN IF NOT EXISTS image_price_8k DECIMAL(20,8);
DO $$
BEGIN
    IF NOT EXISTS (
        SELECT 1 FROM pg_attribute
        WHERE attrelid = 'groups'::regclass AND attname = 'image_price_8k'
          AND NOT attisdropped AND NOT attnotnull AND NOT atthasdef
          AND format_type(atttypid, atttypmod) = 'numeric(20,8)'
    ) THEN
        RAISE EXCEPTION 'groups.image_price_8k must be nullable numeric(20,8) with no default';
    END IF;
END $$;
COMMENT ON COLUMN groups.image_price_8k IS '8K image price in USD, NULL inherits the default';

-- Keep group price changes visible to the auth cache on every replica.
CREATE OR REPLACE FUNCTION enqueue_group_auth_cache_invalidation()
RETURNS TRIGGER
LANGUAGE plpgsql
AS $$
DECLARE
    target_group_id BIGINT;
BEGIN
    target_group_id := OLD.id;
    IF TG_OP = 'UPDATE'
       AND OLD.status IS NOT DISTINCT FROM NEW.status
       AND OLD.is_exclusive IS NOT DISTINCT FROM NEW.is_exclusive
	   AND OLD.name IS NOT DISTINCT FROM NEW.name
	   AND OLD.platform IS NOT DISTINCT FROM NEW.platform
	   AND OLD.subscription_type IS NOT DISTINCT FROM NEW.subscription_type
	   AND OLD.rate_multiplier IS NOT DISTINCT FROM NEW.rate_multiplier
	   AND OLD.upstream_billing_guard_max_multiplier IS NOT DISTINCT FROM NEW.upstream_billing_guard_max_multiplier
	   AND OLD.peak_rate_enabled IS NOT DISTINCT FROM NEW.peak_rate_enabled
	   AND OLD.peak_start IS NOT DISTINCT FROM NEW.peak_start
	   AND OLD.peak_end IS NOT DISTINCT FROM NEW.peak_end
	   AND OLD.peak_rate_multiplier IS NOT DISTINCT FROM NEW.peak_rate_multiplier
	   AND OLD.daily_limit_usd IS NOT DISTINCT FROM NEW.daily_limit_usd
	   AND OLD.weekly_limit_usd IS NOT DISTINCT FROM NEW.weekly_limit_usd
	   AND OLD.monthly_limit_usd IS NOT DISTINCT FROM NEW.monthly_limit_usd
	   AND OLD.allow_image_generation IS NOT DISTINCT FROM NEW.allow_image_generation
	   AND OLD.allow_batch_image_generation IS NOT DISTINCT FROM NEW.allow_batch_image_generation
	   AND OLD.image_rate_independent IS NOT DISTINCT FROM NEW.image_rate_independent
	   AND OLD.image_rate_multiplier IS NOT DISTINCT FROM NEW.image_rate_multiplier
	   AND OLD.image_price_1k IS NOT DISTINCT FROM NEW.image_price_1k
	   AND OLD.image_price_2k IS NOT DISTINCT FROM NEW.image_price_2k
	   AND OLD.image_price_4k IS NOT DISTINCT FROM NEW.image_price_4k
	   AND OLD.image_price_8k IS NOT DISTINCT FROM NEW.image_price_8k
	   AND OLD.batch_image_discount_multiplier IS NOT DISTINCT FROM NEW.batch_image_discount_multiplier
	   AND OLD.batch_image_hold_multiplier IS NOT DISTINCT FROM NEW.batch_image_hold_multiplier
	   AND OLD.video_rate_independent IS NOT DISTINCT FROM NEW.video_rate_independent
	   AND OLD.video_rate_multiplier IS NOT DISTINCT FROM NEW.video_rate_multiplier
	   AND OLD.video_price_480p IS NOT DISTINCT FROM NEW.video_price_480p
	   AND OLD.video_price_720p IS NOT DISTINCT FROM NEW.video_price_720p
	   AND OLD.video_price_1080p IS NOT DISTINCT FROM NEW.video_price_1080p
	   AND OLD.web_search_price_per_call IS NOT DISTINCT FROM NEW.web_search_price_per_call
	   AND OLD.claude_code_only IS NOT DISTINCT FROM NEW.claude_code_only
	   AND OLD.fallback_group_id IS NOT DISTINCT FROM NEW.fallback_group_id
	   AND OLD.fallback_group_id_on_invalid_request IS NOT DISTINCT FROM NEW.fallback_group_id_on_invalid_request
	   AND OLD.model_routing IS NOT DISTINCT FROM NEW.model_routing
	   AND OLD.model_routing_enabled IS NOT DISTINCT FROM NEW.model_routing_enabled
	   AND OLD.mcp_xml_inject IS NOT DISTINCT FROM NEW.mcp_xml_inject
	   AND OLD.supported_model_scopes IS NOT DISTINCT FROM NEW.supported_model_scopes
	   AND OLD.allow_messages_dispatch IS NOT DISTINCT FROM NEW.allow_messages_dispatch
	   AND OLD.require_oauth_only IS NOT DISTINCT FROM NEW.require_oauth_only
	   AND OLD.require_privacy_set IS NOT DISTINCT FROM NEW.require_privacy_set
	   AND OLD.default_mapped_model IS NOT DISTINCT FROM NEW.default_mapped_model
	   AND OLD.messages_dispatch_model_config IS NOT DISTINCT FROM NEW.messages_dispatch_model_config
	   AND OLD.models_list_config IS NOT DISTINCT FROM NEW.models_list_config
	   AND OLD.strict_model_priority_on_model_mismatch IS NOT DISTINCT FROM NEW.strict_model_priority_on_model_mismatch
	   AND OLD.rpm_limit IS NOT DISTINCT FROM NEW.rpm_limit
       AND OLD.deleted_at IS NOT DISTINCT FROM NEW.deleted_at THEN
        RETURN NEW;
    END IF;

    PERFORM enqueue_auth_cache_invalidation(k.key)
    FROM api_keys AS k
    WHERE k.group_id = target_group_id
      AND k.deleted_at IS NULL
      AND k.key <> '';
    IF TG_OP = 'DELETE' THEN
        RETURN OLD;
    END IF;
    RETURN NEW;
END;
$$;
