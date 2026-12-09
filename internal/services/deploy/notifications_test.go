package deploy

import (
	"context"
	"errors"
	"testing"

	"fluxo/internal/database"
)

func TestDeploymentFailureFanoutThroughQueue(t *testing.T) {
	t.Setenv("FLUXO_ENV", "test")
	deploymentTimingDB(t)
	if _, err := database.DB.Exec(`INSERT INTO notification_channels(channel,enabled,settings,secret,revision,updated_at)
		VALUES ('telegram',1,'{}','',1,0),('discord',1,'{}','',1,0),('slack',0,'{}','',1,0);
		INSERT INTO deployments(id,site_id,trigger_source,status) VALUES
		(2,1,'repo_sync','running'),(3,1,'github_webhook','running'),(4,1,'manual','success')`); err != nil {
		t.Fatal(err)
	}
	processDeploymentWithRunner(1, 1, func(context.Context, int, int64, string, string, string, map[string]string, LogBroadcaster) (string, error) {
		return "output stays in Fluxo", errors.New("script failed")
	})
	if err := database.InterruptRunningDeployments(); err != nil {
		t.Fatal(err)
	}
	var count, expected int
	if err := database.DB.QueryRow(`SELECT count(*),
		sum(channel IN ('telegram','discord') AND event_key IN ('deployment:1','deployment:3') AND site='timing.test')
		FROM notification_deliveries`).Scan(&count, &expected); err != nil || count != 4 || expected != count {
		t.Fatal("unexpected deployment fanout", count, expected, err)
	}
}
