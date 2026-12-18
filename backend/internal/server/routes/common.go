package routes

import (
	"crypto/subtle"
	"fmt"
	"net"
	"net/http"
	"runtime"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/runtimeops"
	"github.com/gin-gonic/gin"
)

// RegisterCommonRoutes 注册通用路由（健康检查、状态等）
type VideoRuntime interface {
	VideoSchemaReady() bool
	VideoMetrics() string
}

func RegisterCommonRoutes(r *gin.Engine, cfg *config.Config, video ...VideoRuntime) {
	// 健康检查
	r.GET("/health", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"status": "ok"})
	})
	r.GET("/readyz", func(c *gin.Context) {
		if runtimeops.IsDraining() {
			c.JSON(http.StatusServiceUnavailable, gin.H{"status": "draining"})
			return
		}
		if len(video) > 0 && !video[0].VideoSchemaReady() {
			c.JSON(http.StatusServiceUnavailable, gin.H{"status": "migration_pending"})
			return
		}
		c.JSON(http.StatusOK, gin.H{"status": "ready"})
	})
	r.GET("/metrics", func(c *gin.Context) {
		if !runtimeMetricsRequestAllowed(c, cfg) {
			c.Status(http.StatusNotFound)
			return
		}
		snapshot := runtimeops.Current()
		var memory runtime.MemStats
		runtime.ReadMemStats(&memory)
		body := fmt.Sprintf(
			"# TYPE sub2api_go_active_requests gauge\nsub2api_go_active_requests %d\n"+
				"# TYPE sub2api_go_requests_total counter\nsub2api_go_requests_total %d\n"+
				"# TYPE sub2api_go_server_errors_total counter\nsub2api_go_server_errors_total %d\n"+
				"# TYPE sub2api_go_drain_rejections_total counter\nsub2api_go_drain_rejections_total %d\n"+
				"# TYPE sub2api_go_request_duration_microseconds_total counter\nsub2api_go_request_duration_microseconds_total %d\n"+
				"# TYPE sub2api_go_draining gauge\nsub2api_go_draining %s\n"+
				"# TYPE sub2api_go_goroutines gauge\nsub2api_go_goroutines %d\n"+
				"# TYPE sub2api_go_heap_alloc_bytes gauge\nsub2api_go_heap_alloc_bytes %d\n"+
				"# TYPE sub2api_go_process_uptime_seconds gauge\nsub2api_go_process_uptime_seconds %.3f\n",
			snapshot.ActiveRequests,
			snapshot.TotalRequests,
			snapshot.ServerErrors,
			snapshot.RejectedDraining,
			snapshot.DurationMicros,
			runtimeops.BoolMetric(snapshot.Draining),
			runtime.NumGoroutine(),
			memory.HeapAlloc,
			time.Since(snapshot.StartedAt).Seconds(),
		)
		if len(video) > 0 {
			body += video[0].VideoMetrics()
		}
		body += fmt.Sprintf("# TYPE sub2api_admission_claims_total counter\nsub2api_admission_claims_total %d\n", snapshot.AdmissionClaims)
		body += fmt.Sprintf("# TYPE sub2api_admission_claim_errors_total counter\nsub2api_admission_claim_errors_total %d\n", snapshot.AdmissionErrors)
		body += "# TYPE sub2api_admission_claim_duration_seconds histogram\n"
		labels := [...]string{"0.0005", "0.001", "0.002", "0.005", "0.01", "0.05", "0.1", "+Inf"}
		var cumulative uint64
		for i, count := range snapshot.AdmissionBuckets {
			cumulative += count
			body += fmt.Sprintf("sub2api_admission_claim_duration_seconds_bucket{le=\"%s\"} %d\n", labels[i], cumulative)
		}
		body += fmt.Sprintf("sub2api_admission_claim_duration_seconds_sum %.6f\n", float64(snapshot.AdmissionMicros)/1_000_000)
		body += fmt.Sprintf("sub2api_admission_claim_duration_seconds_count %d\n", snapshot.AdmissionClaims)
		body += fmt.Sprintf("# TYPE sub2api_go_heap_inuse_bytes gauge\nsub2api_go_heap_inuse_bytes %d\n", memory.HeapInuse)
		body += fmt.Sprintf("# TYPE sub2api_go_heap_sys_bytes gauge\nsub2api_go_heap_sys_bytes %d\n", memory.HeapSys)
		body += fmt.Sprintf("# TYPE sub2api_go_stack_inuse_bytes gauge\nsub2api_go_stack_inuse_bytes %d\n", memory.StackInuse)
		body += fmt.Sprintf("# TYPE sub2api_go_gc_cycles_total counter\nsub2api_go_gc_cycles_total %d\n", memory.NumGC)
		body += fmt.Sprintf("# TYPE sub2api_go_gc_pause_seconds_total counter\nsub2api_go_gc_pause_seconds_total %.9f\n", float64(memory.PauseTotalNs)/float64(time.Second))
		body += fmt.Sprintf("# TYPE sub2api_go_gc_cpu_fraction gauge\nsub2api_go_gc_cpu_fraction %.9f\n", memory.GCCPUFraction)
		body += fmt.Sprintf("# TYPE sub2api_preemption_started_total counter\nsub2api_preemption_started_total %d\n", snapshot.PreemptionStarted)
		body += fmt.Sprintf("# TYPE sub2api_preemption_budget_exhausted_total counter\nsub2api_preemption_budget_exhausted_total %d\n", snapshot.PreemptionExhausted)
		body += fmt.Sprintf("# TYPE sub2api_edge_continuation_created_total counter\nsub2api_edge_continuation_created_total %d\n", snapshot.EdgeContinuationCreated)
		body += fmt.Sprintf("# TYPE sub2api_edge_continuation_consumed_total counter\nsub2api_edge_continuation_consumed_total %d\n", snapshot.EdgeContinuationConsumed)
		body += fmt.Sprintf("# TYPE sub2api_edge_continuation_expired_total counter\nsub2api_edge_continuation_expired_total %d\n", snapshot.EdgeContinuationExpired)
		body += fmt.Sprintf("# TYPE sub2api_edge_continuation_missing_total counter\nsub2api_edge_continuation_missing_total %d\n", snapshot.EdgeContinuationMissing)
		body += fmt.Sprintf("# TYPE sub2api_edge_prepare_cache_hits_total counter\nsub2api_edge_prepare_cache_hits_total %d\n", snapshot.EdgePrepareCacheHits)
		body += fmt.Sprintf("# TYPE sub2api_edge_prepare_cache_misses_total counter\nsub2api_edge_prepare_cache_misses_total %d\n", snapshot.EdgePrepareCacheMisses)
		body += fmt.Sprintf("# TYPE sub2api_edge_prepare_cache_evictions_total counter\nsub2api_edge_prepare_cache_evictions_total %d\n", snapshot.EdgePrepareCacheEvictions)
		body += fmt.Sprintf("# TYPE sub2api_fresh_load_requests_total counter\nsub2api_fresh_load_requests_total %d\n", snapshot.FreshLoadRequests)
		body += fmt.Sprintf("# TYPE sub2api_fresh_load_shared_total counter\nsub2api_fresh_load_shared_total %d\n", snapshot.FreshLoadShared)
		body += fmt.Sprintf("# TYPE sub2api_fresh_load_errors_total counter\nsub2api_fresh_load_errors_total %d\n", snapshot.FreshLoadErrors)
		body += fmt.Sprintf("# TYPE sub2api_fresh_load_duration_microseconds_total counter\nsub2api_fresh_load_duration_microseconds_total %d\n", snapshot.FreshLoadMicros)
		body += fmt.Sprintf("# TYPE sub2api_scheduler_snapshot_hits_total counter\nsub2api_scheduler_snapshot_hits_total %d\n", snapshot.SchedulerSnapshotHits)
		body += fmt.Sprintf("# TYPE sub2api_scheduler_snapshot_misses_total counter\nsub2api_scheduler_snapshot_misses_total %d\n", snapshot.SchedulerSnapshotMisses)
		body += fmt.Sprintf("# TYPE sub2api_scheduler_db_fallback_total counter\nsub2api_scheduler_db_fallback_total %d\n", snapshot.SchedulerDBFallbacks)
		c.Data(http.StatusOK, "text/plain; version=0.0.4; charset=utf-8", []byte(body))
	})
	r.POST("/internal/runtime/drain", func(c *gin.Context) {
		secret := ""
		if cfg != nil {
			secret = strings.TrimSpace(cfg.Gateway.OpenAIEdgeRS.InternalSecret)
		}
		provided := strings.TrimSpace(c.GetHeader("X-Sub2API-Edge-Secret"))
		if secret == "" || subtle.ConstantTimeCompare([]byte(provided), []byte(secret)) != 1 {
			c.JSON(http.StatusUnauthorized, gin.H{"error": "unauthorized"})
			return
		}
		runtimeops.SetDraining(true)
		c.JSON(http.StatusOK, gin.H{"status": "draining"})
	})

	// Claude Code 遥测日志（忽略，直接返回200）
	r.POST("/api/event_logging/batch", func(c *gin.Context) {
		c.Status(http.StatusOK)
	})

	// Setup status endpoint (always returns needs_setup: false in normal mode)
	// This is used by the frontend to detect when the service has restarted after setup
	r.GET("/setup/status", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{
			"code": 0,
			"data": gin.H{
				"needs_setup": false,
				"step":        "completed",
			},
		})
	})
}

func runtimeMetricsRequestAllowed(c *gin.Context, cfg *config.Config) bool {
	if c == nil || c.Request == nil {
		return false
	}
	host, _, err := net.SplitHostPort(strings.TrimSpace(c.Request.RemoteAddr))
	if err == nil {
		if ip := net.ParseIP(strings.Trim(host, "[]")); ip != nil {
			// A direct loopback/private ServiceMonitor scrape has no forwarding
			// headers. Requests arriving through any reverse proxy do, including a
			// proxy bound to loopback, and must authenticate: otherwise every public
			// caller would appear to come from the proxy's trusted address.
			if (ip.IsLoopback() || ip.IsPrivate()) && !runtimeMetricsRequestHasForwardingHeaders(c.Request) {
				return true
			}
		}
	}

	secret := ""
	if cfg != nil {
		secret = strings.TrimSpace(cfg.Gateway.OpenAIEdgeRS.InternalSecret)
	}
	provided := strings.TrimSpace(c.GetHeader("X-Sub2API-Edge-Secret"))
	return secret != "" && subtle.ConstantTimeCompare([]byte(provided), []byte(secret)) == 1
}

func runtimeMetricsRequestHasForwardingHeaders(r *http.Request) bool {
	if r == nil {
		return false
	}
	for _, name := range []string{"Forwarded", "X-Forwarded-For", "X-Real-IP", "CF-Connecting-IP"} {
		if strings.TrimSpace(r.Header.Get(name)) != "" {
			return true
		}
	}
	return false
}
