package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestMigrationAndPaging(t *testing.T) {
	dir := t.TempDir()
	if e := os.WriteFile(filepath.Join(dir, "dashboard.json"), []byte(`{"From":5,"History":[{"State":"Sent","Output":123},{"State":"Failed"}]}`), 0600); e != nil {
		t.Fatal(e)
	}
	d := new(dashboard)
	if e := d.openState(dir); e != nil {
		t.Fatal(e)
	}
	if d.From != 5 || d.stats.Jobs != 2 || d.History[0].State != "Sent" {
		t.Fatal(d.stats)
	}
	d.OpenAccess = true
	d.Parallel = 2
	for i := 0; i < 100; i++ {
		d.record(entry{State: "Cancelled"})
	}
	if e := d.saveState(); e != nil {
		t.Fatal(e)
	}
	d.db.Close()
	d = new(dashboard)
	if e := d.openState(dir); e != nil {
		t.Fatal(e)
	}
	defer d.db.Close()
	if !d.OpenAccess || d.Parallel != 2 || len(d.History) != 100 || d.stats != (totals{102, 1, 1, 123}) {
		t.Fatal(d.stats)
	}
	page, e := d.historyPage(100)
	if e != nil || len(page) != 2 || page[0].State != "Sent" {
		t.Fatal(e, page)
	}
}
func TestParallelJobs(t *testing.T) {
	d := new(dashboard)
	d.Parallel = 2
	x, stopX := context.WithCancel(context.Background())
	defer stopX()
	y, stopY := context.WithCancel(context.Background())
	defer stopY()
	q := request{Op: "convert", Path: "x"}
	a, _ := d.begin("a", q, stopX, true)
	b, _ := d.begin("b", q, stopY, true)
	if a == nil || b == nil {
		t.Fatal("expected two jobs")
	}
	if j, _ := d.begin("c", q, nil, true); j != nil {
		t.Fatal("limit")
	}
	if err := d.action("cancel", a.ID, 0, 0); err != nil || x.Err() == nil || y.Err() != nil {
		t.Fatal("wrong cancellation")
	}
	d.Parallel = 1
	d.finish(a, true)
	if j, _ := d.begin("c", q, nil, true); j != nil {
		t.Fatal("limit reduced")
	}
	d.finish(b, false)
	if j, _ := d.begin("c", q, nil, true); j == nil {
		t.Fatal("slot not freed")
	}
}
