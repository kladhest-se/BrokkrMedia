package main

import (
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"

	_ "modernc.org/sqlite"
)

type totals struct{ Jobs, Sent, Failed, Output int64 }

func (d *dashboard) openState(dir string) error {
	db, err := sql.Open("sqlite", filepath.Join(dir, "dashboard.sqlite"))
	if err != nil {
		return err
	}
	db.SetMaxOpenConns(1)
	d.db = db
	_, err = db.Exec(`CREATE TABLE IF NOT EXISTS worker (id INTEGER PRIMARY KEY, data BLOB NOT NULL);
 CREATE TABLE IF NOT EXISTS jobs (seq INTEGER PRIMARY KEY, state TEXT NOT NULL, output INTEGER NOT NULL, data BLOB NOT NULL);
 CREATE INDEX IF NOT EXISTS by_state ON jobs(state,seq);
 CREATE INDEX IF NOT EXISTS by_remote_job ON jobs(json_extract(CAST(data AS TEXT),'$.ID'),json_extract(CAST(data AS TEXT),'$.Client'),seq);
 CREATE INDEX IF NOT EXISTS by_finish ON jobs(json_extract(CAST(data AS TEXT),'$.Finished'));
 CREATE TABLE IF NOT EXISTS usage (stamp INTEGER,name TEXT,value REAL,PRIMARY KEY(stamp,name));`)
	if err != nil {
		return err
	}
	var state []byte
	err = db.QueryRow("SELECT data FROM worker WHERE id=1").Scan(&state)
	if err == sql.ErrNoRows {
		// Import once, keeping the previous file as a backup.
		old, e := os.ReadFile(filepath.Join(dir, "dashboard.json"))
		if e != nil && !os.IsNotExist(e) {
			return e
		}
		if e == nil {
			if e = json.Unmarshal(old, &d.ledger); e != nil {
				return e
			}
			d.OpenAccess = false
			for i := len(d.History) - 1; i >= 0; i-- {
				d.pending = append(d.pending, d.History[i])
			}
		}
		if err = d.saveState(); err != nil {
			return err
		}
	} else if err != nil {
		return err
	} else if err = json.Unmarshal(state, &d.ledger); err != nil {
		return err
	}
	err = db.QueryRow(`SELECT count(*), count(*) FILTER(WHERE state='Sent'), count(*) FILTER(WHERE state='Failed'), coalesce(sum(output) FILTER(WHERE state='Sent'),0) FROM jobs`).Scan(&d.stats.Jobs, &d.stats.Sent, &d.stats.Failed, &d.stats.Output)
	if err != nil {
		return err
	}
	d.History, err = d.historyPage(0)
	return err
}

func (d *dashboard) historyPage(offset int) ([]entry, error) {
	page, _, err := d.filteredPage(offset, "", "")
	return page, err
}

func (d *dashboard) filteredPage(offset int, state, search string) ([]entry, int64, error) {
	var count int64
	var args []any
	where := ""
	if state != "" {
		where = " WHERE state=?"
		args = append(args, state)
	}
	if search != "" {
		if where == "" {
			where = " WHERE "
		} else {
			where += " AND "
		}
		where += "instr(lower(json_extract(CAST(data AS TEXT),'$.File')),lower(?))>0"
		args = append(args, search)
	}
	if err := d.db.QueryRow("SELECT count(*) FROM jobs"+where, args...).Scan(&count); err != nil {
		return nil, 0, err
	}
	rows, err := d.db.Query("SELECT data FROM jobs"+where+" ORDER BY seq DESC LIMIT 100 OFFSET ?", append(args, offset)...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	var page []entry
	for rows.Next() {
		var data []byte
		var j entry
		if err = rows.Scan(&data); err != nil {
			return nil, 0, err
		}
		if err = json.Unmarshal(data, &j); err != nil {
			return nil, 0, err
		}
		page = append(page, j)
	}
	return page, count, rows.Err()
}

func (d *dashboard) saveState() error {
	if d.db == nil {
		return nil
	}
	state := d.ledger
	state.History = nil
	b, err := json.Marshal(state)
	if err != nil {
		return err
	}
	tx, err := d.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.Exec("INSERT OR REPLACE INTO worker(id,data) VALUES(1,?)", b); err != nil {
		return err
	}
	for _, j := range d.pending {
		data, e := json.Marshal(j)
		if e != nil {
			return e
		}
		if _, err = tx.Exec("INSERT INTO jobs(state,output,data) VALUES(?,?,?)", j.State, j.Output, data); err != nil {
			return err
		}
	}
	if err = tx.Commit(); err == nil {
		d.pending = nil
	}
	return err
}
