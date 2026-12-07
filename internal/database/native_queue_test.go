package database

import (
	"context"
	"path/filepath"
	"testing"
)

func TestNativeQueueExtensionAdoptsOnlyWhollyAbsentTable(t *testing.T) {
	old := DB
	t.Cleanup(func() {
		if DB != nil {
			DB.Close()
		}
		DB = old
	})
	file := filepath.Join(t.TempDir(), "panel.db")
	if err := InitBaseDB(file); err != nil {
		t.Fatal(err)
	}
	if _, err := DB.Exec("INSERT INTO sites(id,domain,path,app_type) VALUES(1,'queue.test','/home/fluxo/queue.test','laravel-rust'); INSERT INTO native_queue_workers(site_id,queues,concurrency) VALUES(1,'high,default',4)"); err != nil {
		t.Fatal(err)
	}
	DB.Close()
	if err := InitBaseDB(file); err != nil {
		t.Fatal(err)
	}
	var queues string
	if err := DB.QueryRow("SELECT queues FROM native_queue_workers WHERE site_id=1").Scan(&queues); err != nil || queues != "high,default" {
		t.Fatal("saved worker settings lost")
	}
	if _, err := DB.Exec("DROP TABLE native_queue_workers"); err != nil {
		t.Fatal(err)
	}
	DB.Close()
	if err := InitBaseDB(file); err != nil {
		t.Fatal("wholly absent additive extension refused:", err)
	}
	absent, err := absentNativeQueueSchema(context.Background(), DB)
	if err != nil || absent {
		t.Fatal("extension was not created")
	}
	if _, err := DB.Exec("DROP TABLE native_queue_workers; CREATE TABLE native_queue_workers(site_id INTEGER PRIMARY KEY,queues TEXT)"); err != nil {
		t.Fatal(err)
	}
	DB.Close()
	if err := InitBaseDB(file); err == nil {
		t.Fatal("partial native queue storage was silently adopted")
	}
}
