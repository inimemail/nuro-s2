//go:build integration

package repository

import (
	"context"
	"database/sql"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/Wei-Shaw/sub2api/migrations"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestAlertEventStatusRequiresExistingRow(t *testing.T) {
	ctx := t.Context()
	r := &opsRepository{db: integrationDB}
	now := time.Now().UTC()
	event, err := r.CreateAlertEvent(ctx, &service.OpsAlertEvent{Status: "firing", Severity: "P1", FiredAt: now})
	require.NoError(t, err)
	t.Cleanup(func() { _, _ = integrationDB.Exec("DELETE FROM ops_alert_events WHERE id=$1", event.ID) })
	require.NoError(t, r.UpdateAlertEventStatus(ctx, event.ID, service.OpsAlertStatusManualResolved, &now))
	got, err := r.GetAlertEventByID(ctx, event.ID)
	require.NoError(t, err)
	require.Equal(t, service.OpsAlertStatusManualResolved, got.Status)
	_, err = integrationDB.ExecContext(ctx, "DELETE FROM ops_alert_events WHERE id=$1", event.ID)
	require.NoError(t, err)
	require.ErrorIs(t, r.UpdateAlertEventStatus(ctx, event.ID, service.OpsAlertStatusManualResolved, &now), sql.ErrNoRows)
}

func TestAlertSilenceScopeVersionAndGlobal(t *testing.T) {
	ctx := context.Background()
	r := &opsRepository{db: integrationDB}
	rule, err := r.CreateAlertRule(ctx, &service.OpsAlertRule{Name: "scope-check", Severity: "P1", MetricType: "error_rate", Operator: ">", WindowMinutes: 5, Enabled: true})
	require.NoError(t, err)
	t.Cleanup(func() {
		_, _ = integrationDB.Exec("DELETE FROM ops_alert_silences WHERE rule_id=$1", rule.ID)
		_ = r.DeleteAlertRule(ctx, rule.ID)
	})
	filters, version, err := r.GetAlertRuleScope(ctx, rule.ID)
	require.NoError(t, err)
	require.Empty(t, filters)
	now := time.Now()
	input := &service.OpsAlertSilence{RuleID: rule.ID, Until: now.Add(time.Hour)}
	saved, err := r.CreateAlertSilence(ctx, input, version)
	require.NoError(t, err)
	require.NotZero(t, saved.ID)
	for _, tc := range []struct {
		platform string
		at       time.Time
		want     bool
	}{{"", now, true}, {"openai", now, false}, {"", now.Add(2 * time.Hour), false}} {
		got, err := r.IsAlertSilenced(ctx, rule.ID, tc.platform, nil, nil, tc.at)
		require.NoError(t, err)
		require.Equal(t, tc.want, got)
	}
	group, other := int64(7), int64(8)
	region, elsewhere := "eu", "us"
	input.Platform = "openai"
	input.GroupID = &group
	input.Region = &region
	_, err = r.CreateAlertSilence(ctx, input, version)
	require.NoError(t, err)
	for _, tc := range []struct {
		group  *int64
		region *string
		want   bool
	}{{&group, &region, true}, {&other, &region, false}, {&group, &elsewhere, false}, {&group, nil, false}, {nil, &region, false}} {
		silenced, err := r.IsAlertSilenced(ctx, rule.ID, input.Platform, tc.group, tc.region, now)
		require.NoError(t, err)
		require.Equal(t, tc.want, silenced)
	}
	_, err = integrationDB.Exec("UPDATE ops_alert_rules SET updated_at=updated_at+interval '1 second' WHERE id=$1", rule.ID)
	require.NoError(t, err)
	_, err = r.CreateAlertSilence(ctx, input, version)
	require.ErrorIs(t, err, sql.ErrNoRows)
	_, v2, err := r.GetAlertRuleScope(ctx, rule.ID)
	require.NoError(t, err)
	require.NoError(t, r.DeleteAlertRule(ctx, rule.ID))
	_, err = r.CreateAlertSilence(ctx, input, v2)
	require.ErrorIs(t, err, sql.ErrNoRows)
}

func TestAlertSilenceMigrationPreservesData(t *testing.T) {
	ctx := context.Background()
	tx, err := integrationDB.BeginTx(ctx, nil)
	require.NoError(t, err)
	defer tx.Rollback()
	ddl, err := migrations.FS.ReadFile("264_recreate_ops_alert_silences.sql")
	require.NoError(t, err)
	run := func(q string) { t.Helper(); _, err := tx.ExecContext(ctx, q); require.NoError(t, err) }
	run("CREATE SCHEMA silence_upgrade_check")
	run("SET LOCAL search_path = silence_upgrade_check")
	run(string(ddl))
	run("INSERT INTO ops_alert_silences(rule_id,platform,until) VALUES(1,'',now())")
	run("DROP INDEX idx_ops_alert_silences_lookup")
	run(string(ddl))
	run(string(ddl))
	var rows int
	require.NoError(t, tx.QueryRowContext(ctx, "SELECT count(*) FROM ops_alert_silences").Scan(&rows))
	require.Equal(t, 1, rows)
	run("DROP INDEX idx_ops_alert_silences_lookup")
	run("CREATE INDEX idx_ops_alert_silences_lookup ON ops_alert_silences(rule_id)")
	_, err = tx.ExecContext(ctx, string(ddl))
	require.ErrorContains(t, err, "Incompatible ops_alert_silences")
}

func TestAlertSilenceMigrationParallelStartup(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	results := make(chan error, 2)
	for range 2 {
		go func() { results <- ApplyMigrations(ctx, integrationDB) }()
	}
	for range 2 {
		require.NoError(t, <-results)
	}
}

func TestAlertSilenceScopeLookupScale(t *testing.T) {
	tx, err := integrationDB.Begin()
	require.NoError(t, err)
	defer tx.Rollback()
	exec := func(stmt string) { t.Helper(); _, err := tx.Exec(stmt); require.NoError(t, err) }
	exec("CREATE TEMP TABLE ops_alert_rules(id BIGINT PRIMARY KEY,filters jsonb,updated_at timestamp with time zone DEFAULT NOW()) ON COMMIT DROP")
	exec("INSERT INTO ops_alert_rules(id) VALUES (1)")
	for _, n := range []int{1, 10000} {
		if n > 1 {
			exec("INSERT INTO ops_alert_rules(id) SELECT generate_series(2,10000)")
		}
		exec("ANALYZE ops_alert_rules")
		var plan string
		require.NoError(t, tx.QueryRow("EXPLAIN (ANALYZE,FORMAT JSON) SELECT filters, updated_at FROM ops_alert_rules WHERE id=$1", 1).Scan(&plan))
		root := gjson.Parse(plan).Get("0.Plan")
		require.EqualValues(t, 1, root.Get("Actual Rows").Int())
		t.Logf("rules=%d plan=%s rows=1", n, root.Get("Node Type").String())
		if n > 1 {
			require.Contains(t, root.Get("Node Type").String(), "Index")
		}
	}
}
