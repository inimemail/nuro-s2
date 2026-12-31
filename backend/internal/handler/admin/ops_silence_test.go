package admin

import (
	"context"
	"database/sql"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

type alertScopeStub struct{ service.OpsRepository }

func (alertScopeStub) GetAlertRuleScope(_ context.Context, id int64) (map[string]any, time.Time, error) {
	if id != 2 {
		return nil, time.Time{}, sql.ErrNoRows
	}
	return map[string]any{"platform": "openai", "region": "eu"}, time.Unix(1, 0), nil
}
func (alertScopeStub) CreateAlertSilence(_ context.Context, input *service.OpsAlertSilence, _ time.Time) (*service.OpsAlertSilence, error) {
	return input, nil
}
func (alertScopeStub) UpdateAlertEventStatus(context.Context, int64, string, *time.Time) error {
	return sql.ErrNoRows
}

func TestAlertEventStatusMissingReturnsNotFound(t *testing.T) {
	h := NewOpsHandler(service.NewOpsService(alertScopeStub{}, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil))
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Params = gin.Params{{Key: "id", Value: "8"}}
	c.Request = httptest.NewRequest("PUT", "/", strings.NewReader(`{"status":"manual_resolved"}`))
	h.UpdateAlertEventStatus(c)
	require.Equal(t, 404, rec.Code)
	require.False(t, gjson.Get(rec.Body.String(), "data.updated").Exists())
}

func TestAlertSilenceHandlerReturnsServerScope(t *testing.T) {
	svc := service.NewOpsService(alertScopeStub{}, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
	h := NewOpsHandler(svc)
	for _, tc := range []struct {
		rule   string
		status int
	}{{"1", 404}, {"2", 200}} {
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest("POST", "/", strings.NewReader(`{"rule_id":`+tc.rule+`,"platform":"fake","group_id":24,"until":"`+time.Now().Add(time.Hour).Format(time.RFC3339)+`"}`))
		h.CreateAlertSilence(c)
		require.Equal(t, tc.status, rec.Code)
		if tc.status == 200 {
			r := gjson.Parse(rec.Body.String())
			require.Equal(t, "openai", r.Get("data.platform").String())
			require.Equal(t, "eu", r.Get("data.region").String())
			require.False(t, r.Get("data.group_id").Exists())
		}
	}
}
