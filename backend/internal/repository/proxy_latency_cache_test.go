package repository

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
)

func TestProxyLatencyCacheKeepsNewestSnapshotsAtomically(t *testing.T) {
	server := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: server.Addr()})
	t.Cleanup(func() { _ = client.Close() })
	cache := NewProxyLatencyCache(client)

	qualityAt := int64(1_900_000_000)
	newestAt := time.UnixMilli(1_900_000_000_123)
	require.NoError(t, cache.SetProxyLatency(context.Background(), 17, &service.ProxyLatencyInfo{
		Success: true, Message: "latest latency", UpdatedAt: newestAt,
		LatencyCheckedAt: newestAt, LatencyCheckedAtUnixMilli: newestAt.UnixMilli(),
		IPAddress: "192.0.2.17", QualityStatus: "healthy", QualityScore: intPtr(91),
		QualityCheckedAt: &qualityAt, QualityCheckedAtUnixMilli: qualityAt * 1000,
	}))

	staleAt := newestAt.Add(-time.Minute)
	staleQualityAt := qualityAt - 60
	require.NoError(t, cache.SetProxyLatency(context.Background(), 17, &service.ProxyLatencyInfo{
		Success: false, Message: "late failure", UpdatedAt: staleAt,
		LatencyCheckedAt: staleAt, LatencyCheckedAtUnixMilli: staleAt.UnixMilli(),
		QualityStatus: "failed", QualityCheckedAt: &staleQualityAt,
		QualityCheckedAtUnixMilli: staleQualityAt * 1000,
	}))

	loaded, err := cache.GetProxyLatencies(context.Background(), []int64{17})
	require.NoError(t, err)
	require.Equal(t, "latest latency", loaded[17].Message)
	require.Equal(t, "192.0.2.17", loaded[17].IPAddress)
	require.Equal(t, newestAt.UnixMilli(), loaded[17].LatencyCheckedAtUnixMilli)
	require.Equal(t, "healthy", loaded[17].QualityStatus)
	require.Equal(t, qualityAt*1000, loaded[17].QualityCheckedAtUnixMilli)
}

func TestProxyLatencyCacheConcurrentWritesRetainLatestProbe(t *testing.T) {
	server := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: server.Addr()})
	t.Cleanup(func() { _ = client.Close() })
	cache := NewProxyLatencyCache(client)

	const writes = 40
	var workers sync.WaitGroup
	errors := make(chan error, writes)
	for version := 1; version <= writes; version++ {
		version := version
		workers.Add(1)
		go func() {
			defer workers.Done()
			checkedAt := time.UnixMilli(int64(version))
			errors <- cache.SetProxyLatency(context.Background(), 23, &service.ProxyLatencyInfo{
				Success: true, Message: fmt.Sprintf("probe-%d", version),
				UpdatedAt: checkedAt, LatencyCheckedAt: checkedAt,
				LatencyCheckedAtUnixMilli: checkedAt.UnixMilli(),
			})
		}()
	}
	workers.Wait()
	close(errors)
	for err := range errors {
		require.NoError(t, err)
	}

	loaded, err := cache.GetProxyLatencies(context.Background(), []int64{23})
	require.NoError(t, err)
	require.Equal(t, "probe-40", loaded[23].Message)
	require.Equal(t, int64(40), loaded[23].LatencyCheckedAtUnixMilli)
}

func TestProxyLatencyCacheKeepsMissingFieldsFromNewestProbe(t *testing.T) {
	server := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: server.Addr()})
	t.Cleanup(func() { _ = client.Close() })
	cache := NewProxyLatencyCache(client)
	ctx := context.Background()

	newestAt := time.Unix(1_900_000_060, 0)
	newestQuality := newestAt.Unix()
	require.NoError(t, cache.SetProxyLatency(ctx, 30, &service.ProxyLatencyInfo{
		UpdatedAt: newestAt, Message: "connection failed", QualityStatus: "failed", QualityCheckedAt: &newestQuality,
	}))
	oldestAt := newestAt.Add(-time.Minute)
	oldestQuality, latency := oldestAt.Unix(), int64(5)
	require.NoError(t, cache.SetProxyLatency(ctx, 30, &service.ProxyLatencyInfo{
		UpdatedAt: oldestAt, Success: true, LatencyMs: &latency, IPAddress: "192.0.2.30", Country: "CA",
		QualityStatus: "challenge", QualityCheckedAt: &oldestQuality, QualityCFRay: "previous-ray",
	}))

	loaded, err := cache.GetProxyLatencies(ctx, []int64{30})
	require.NoError(t, err)
	probe := loaded[30]
	require.False(t, probe.Success)
	require.Equal(t, "connection failed", probe.Message)
	require.Nil(t, probe.LatencyMs)
	require.Empty(t, probe.IPAddress)
	require.Empty(t, probe.Country)
	require.Equal(t, "failed", probe.QualityStatus)
	require.Empty(t, probe.QualityCFRay)
}

func TestProxyLatencyCacheRejectsLateProbeForPreviousRevision(t *testing.T) {
	server := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: server.Addr()})
	t.Cleanup(func() { _ = client.Close() })
	cache := NewProxyLatencyCache(client)
	ctx := context.Background()

	changedAt := time.Unix(1_900_000_000, 123_000)
	oldRevision := changedAt.UnixMicro() - 1
	oldQuality := changedAt.Add(time.Second).Unix()
	oldProbe := &service.ProxyLatencyInfo{
		ProxyRevision: oldRevision, UpdatedAt: changedAt.Add(time.Second), Success: true,
		IPAddress: "192.0.2.31", QualityStatus: "healthy", QualityCheckedAt: &oldQuality,
	}
	require.NoError(t, cache.SetProxyLatency(ctx, 31, oldProbe))
	newProbe := &service.ProxyLatencyInfo{
		ProxyRevision: changedAt.UnixMicro(), UpdatedAt: changedAt.Add(time.Millisecond),
		Success: true, IPAddress: "192.0.2.32",
	}
	require.NoError(t, cache.SetProxyLatency(ctx, 31, newProbe))
	require.NoError(t, cache.SetProxyLatency(ctx, 31, oldProbe))

	loaded, err := cache.GetProxyLatencies(ctx, []int64{31})
	require.NoError(t, err)
	require.Equal(t, newProbe.ProxyRevision, loaded[31].ProxyRevision)
	require.Equal(t, newProbe.IPAddress, loaded[31].IPAddress)
	require.Nil(t, loaded[31].QualityCheckedAt)
	require.Empty(t, loaded[31].QualityStatus)
}

func TestProxyLatencyCacheDoesNotReplaceLegacySnapshotWithUntimedData(t *testing.T) {
	server := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: server.Addr()})
	t.Cleanup(func() { _ = client.Close() })
	cache := NewProxyLatencyCache(client)

	legacy := `{"success":true,"message":"legacy probe","updated_at":"2026-11-29T00:00:00Z","ip_address":"192.0.2.29","quality_status":"healthy","quality_score":87,"quality_checked_at":1795910400}`
	require.NoError(t, client.Set(context.Background(), proxyLatencyKey(29), legacy, 0).Err())
	require.NoError(t, cache.SetProxyLatency(context.Background(), 29, &service.ProxyLatencyInfo{
		Success: false, Message: "empty snapshot",
	}))

	loaded, err := cache.GetProxyLatencies(context.Background(), []int64{29})
	require.NoError(t, err)
	require.Equal(t, "legacy probe", loaded[29].Message)
	require.Equal(t, "192.0.2.29", loaded[29].IPAddress)
	require.Equal(t, "healthy", loaded[29].QualityStatus)
}

func intPtr(value int) *int {
	return &value
}
