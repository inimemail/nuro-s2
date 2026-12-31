package service

import (
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
)

func clientRetryAfterSeconds(delay time.Duration, cfg *config.Config) int {
	if delay <= 0 {
		return 0
	}
	limit := 300
	if cfg != nil && cfg.Gateway.RetryAfterMaxSeconds > 0 {
		limit = cfg.Gateway.RetryAfterMaxSeconds
	}
	return min(int((delay-1)/time.Second)+1, limit)
}

func retryAfterResponseHeaders(headers http.Header) http.Header {
	out := make(http.Header, 2)
	for _, key := range []string{"Retry-After", "Retry-After-Ms"} {
		if value := headers.Get(key); value != "" {
			out.Set(key, value)
		}
	}
	return out
}

// SetClientRetryAfter writes only a downstream response hint.
func SetClientRetryAfter(c *gin.Context, status int, headers http.Header, body []byte, cfg *config.Config) {
	if c == nil || c.Writer.Written() || c.Writer.Header().Get("Retry-After") != "" || status != http.StatusTooManyRequests || isOpenAIUpstreamCapacityShedEvent(body) {
		return
	}
	for _, hint := range []struct {
		value string
		unit  time.Duration
	}{
		{headers.Get("Retry-After"), time.Second},
		{headers.Get("Retry-After-Ms"), time.Millisecond},
		{gjson.GetBytes(body, "error.headers.retry-after").String(), time.Second},
		{gjson.GetBytes(body, "response.error.headers.retry-after").String(), time.Second},
		{gjson.GetBytes(body, "error.headers.retry-after-ms").String(), time.Millisecond},
		{gjson.GetBytes(body, "response.error.headers.retry-after-ms").String(), time.Millisecond},
	} {
		raw := strings.TrimSpace(hint.value)
		var delay time.Duration
		if value, err := strconv.ParseFloat(raw, 64); err == nil && value > 0 && !math.IsInf(value, 0) {
			nanos := math.Ceil(value * float64(hint.unit))
			if nanos >= float64(math.MaxInt64) {
				delay = time.Duration(math.MaxInt64)
			} else {
				delay = time.Duration(nanos)
			}
		} else if hint.unit == time.Second {
			if date, err := http.ParseTime(raw); err == nil {
				delay = time.Until(date)
			}
		}
		if seconds := clientRetryAfterSeconds(delay, cfg); seconds > 0 {
			c.Header("Retry-After", strconv.Itoa(seconds))
			return
		}
	}
}
