//go:build unit

package service

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

type startupMonitor struct {
	stubMonitorSvc
	loads   atomic.Int32
	entered chan struct{}
	release chan struct{}
	fail    bool
}

func (s *startupMonitor) ListEnabledMonitors(ctx context.Context) ([]*ChannelMonitor, error) {
	s.loads.Add(1)
	if s.fail {
		return nil, errors.New("temporary")
	}
	close(s.entered)
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-s.release:
		return s.enabled, nil
	}
}
func TestMonitorStartupChangesAndStop(t *testing.T) {
	m := &ChannelMonitor{ID: 1, Name: "initial", Enabled: true, IntervalSeconds: 60}
	svc := &startupMonitor{entered: make(chan struct{}), release: make(chan struct{})}
	svc.enabled = []*ChannelMonitor{m, {ID: 2, Enabled: true, IntervalSeconds: 60}}
	r := newChannelMonitorRunner(svc, nil)
	started := make(chan struct{})
	go func() { defer close(started); r.Start() }()
	<-svc.entered
	r.Schedule(&ChannelMonitor{ID: 1, Name: "edited", Enabled: true, IntervalSeconds: 30})
	ptr := runnerTaskPtr(r, 1)
	r.Unschedule(2)
	close(svc.release)
	<-started
	require.Same(t, ptr, runnerTaskPtr(r, 1))
	require.Nil(t, runnerTaskPtr(r, 2))
	r.Start()
	require.EqualValues(t, 1, svc.loads.Load())
	stoppedWithin(t, r, time.Second)
	r.Stop()
}
func TestMonitorStartupFailureCancellation(t *testing.T) {
	s := &startupMonitor{fail: true}
	r := newChannelMonitorRunner(s, nil)
	r.Start()
	r.Start()
	stoppedWithin(t, r, time.Second)
	require.EqualValues(t, 1, s.loads.Load())
	require.Nil(t, r.loadingChanges)
}

type recoveringMonitor struct {
	stubMonitorSvc
	calls atomic.Int32
}

func (s *recoveringMonitor) ListEnabledMonitors(context.Context) ([]*ChannelMonitor, error) {
	if s.calls.Add(1) < 3 {
		return nil, errors.New("transient")
	}
	return s.enabled, nil
}
func TestMonitorStartupRecoversOnce(t *testing.T) {
	svc := &recoveringMonitor{}
	m := &ChannelMonitor{ID: 3, Name: "steady", Enabled: true, IntervalSeconds: 300}
	svc.enabled = []*ChannelMonitor{m, {ID: 4, Enabled: true, IntervalSeconds: 300}}
	r := newChannelMonitorRunner(svc, nil)
	waits := make(chan time.Duration, 4)
	ticks := make(chan time.Time, 2)
	r.startWithTimer(func(delay time.Duration) <-chan time.Time { waits <- delay; return ticks })
	defer r.Stop()
	r.Schedule(m)
	old := runnerTaskPtr(r, 3)
	for _, upper := range []time.Duration{5 * time.Second, 10 * time.Second} {
		select {
		case delay := <-waits:
			require.LessOrEqual(t, delay, upper)
			require.GreaterOrEqual(t, delay, upper*9/10)
			ticks <- time.Now()
		case <-time.After(3 * time.Second):
			t.Fatal("missing startup retry")
		}
	}
	require.Eventually(t, func() bool { return runnerTaskCount(r) == 2 }, 3*time.Second, time.Millisecond)
	require.EqualValues(t, 3, svc.calls.Load())
	require.Same(t, old, runnerTaskPtr(r, 3))
	require.Empty(t, waits)
}
