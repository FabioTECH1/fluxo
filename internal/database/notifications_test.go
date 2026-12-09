package database

import (
	"testing"
)

func TestNotificationSchemaAcceptsPredecessorAndQueuesOnlyScheduledBackupFailures(t *testing.T) {
	path := baseDB(t)
	if _, err := DB.Exec(`DROP TABLE notification_deliveries; DROP TABLE notification_channels;
		INSERT INTO sites(id,domain,path) VALUES(1,'one.test','/one'),(2,'two.test','/two')`); err != nil {
		t.Fatal(err)
	}
	DB.Close()
	if err := InitBaseDB(path); err != nil {
		t.Fatal("additive upgrade refused", err)
	}
	if _, err := DB.Exec(`INSERT INTO notification_channels(channel,enabled,settings,secret,revision,updated_at)
		VALUES ('email',1,'{}','',1,0),('slack',0,'{}','',1,0);
		INSERT INTO backup_runs(id,plan_id,plan_name,destination_id,destination_name,site_id,site_domain,trigger,status)
		VALUES ('scheduled',1,'Plan',1,'Destination',1,'one.test','scheduled','running'),
		       ('manual',1,'Plan',1,'Destination',2,'two.test','manual','running'),
		       ('interrupted',1,'Plan',1,'Destination',2,'two.test','scheduled','running')`); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"scheduled", "scheduled", "manual"} {
		if err := MarkBackupRunFailed(id, "detail belongs in the panel"); err != nil {
			t.Fatal(err)
		}
	}
	if err := MarkInterruptedBackupRunsFailed(); err != nil {
		t.Fatal(err)
	}
	var total, matching int
	if err := DB.QueryRow(`SELECT count(*), sum(channel='email' AND (event_key='backup:scheduled' OR event_key='backup:interrupted'))
		FROM notification_deliveries`).Scan(&total, &matching); err != nil || total != 2 || matching != total {
		t.Fatal("unexpected scheduled backup fanout", total, matching, err)
	}
}
