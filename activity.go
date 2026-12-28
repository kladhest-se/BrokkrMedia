package main

import (
	"fmt"
	"log"
	"os"

	"strconv"
	"strings"
	"time"
)

type counters struct{ total, idle int64 }

func readCPU() counters {
	b, err := os.ReadFile("/proc/stat")
	if err != nil {
		return counters{}
	}
	return parseCPU(strings.SplitN(string(b), "\n", 2)[0])
}

func parseCPU(line string) counters {
	var u, n, s, i, w, irq, soft, steal int64
	if _, err := fmt.Sscanf(line, "cpu %d %d %d %d %d %d %d %d", &u, &n, &s, &i, &w, &irq, &soft, &steal); err != nil {
		return counters{}
	}
	return counters{u + n + s + i + w + irq + soft + steal, i + w}
}

func (c counters) busy(prev counters) *float64 {
	total, idle := c.total-prev.total, c.idle-prev.idle
	if prev.total <= 0 || total <= 0 || idle < 0 || idle > total {
		return nil
	}
	pct := 100 * float64(total-idle) / float64(total)
	return &pct
}

// Keep each device separate, including GPUs that cannot encode both codecs.
func (w *Worker) monitorUsage() {
	prev := readCPU()
	last := prev
	tick := time.NewTicker(3 * time.Second)
	defer tick.Stop()
	nv := false
	for _, a := range w.cards {
		if a.Mode == "nvenc" && a.ID != "" {
			nv = true
		}
	}
	for {
		sums := map[string]float64{}
		counts := map[string]int{}
		for range 20 {
			<-tick.C
			live := bucket{GPUs: map[string]float64{}}
			var readings map[string]float64
			if nv {
				_, readings = nvidiaSnapshot()
			}
			for _, a := range w.cards {
				if a.ID == "" || a.Mode == "cpu" {
					continue
				}
				value, ok := readings[a.ID]
				if a.sensor != "" {
					n, err := strconv.Atoi(readText(a.sensor))
					value, ok = float64(n), err == nil && n >= 0 && n <= 100
				}
				if ok {
					live.GPUs[a.Label] = value
					sums[a.Label] += value
					counts[a.Label]++
				}
			}
			current := readCPU()
			live.CPU = current.busy(last)
			last = current
			w.ui.Lock()
			w.ui.live = live
			w.ui.Unlock()
		}
		current := readCPU()
		samples := map[string]float64{}
		if pct := current.busy(prev); pct != nil {
			samples["cpu"] = *pct
		}
		for label, sum := range sums {
			samples[label] = sum / float64(counts[label])
		}
		if w.ui.db != nil {
			if err := w.ui.saveUsage(time.Now().Unix(), samples); err != nil {
				log.Print("Saving usage: ", err)
			}
		}
		prev = current
	}
}

func (d *dashboard) saveUsage(now int64, samples map[string]float64) error {
	tx, err := d.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for name, v := range samples {
		if _, err = tx.Exec("INSERT OR REPLACE INTO usage VALUES(?,?,?)", now, name, v); err != nil {
			return err
		}
	}
	if _, err = tx.Exec("DELETE FROM usage WHERE stamp < ?", now-366*86400); err != nil {
		return err
	}
	return tx.Commit()
}

type bucket struct {
	Start, End, Jobs, Sent, Failed, Bytes int64
	CPU                                   *float64
	GPUs                                  map[string]float64
}

func (d *dashboard) activity(now time.Time, period string) ([]bucket, error) {
	var start time.Time
	switch period {
	case "1h", "6h", "12h", "24h", "7d":
		hours := map[string]int{"1h": 1, "6h": 6, "12h": 12, "24h": 24, "7d": 168}
		start = now.Add(-time.Duration(hours[period]) * time.Hour)
	case "1m", "6m", "12m":
		months := map[string]int{"1m": 1, "6m": 6, "12m": 12}
		first := now.AddDate(0, 0, 1-now.Day()).AddDate(0, -months[period], 0)
		last := first.AddDate(0, 1, -1).Day()
		start = first.AddDate(0, 0, min(last, now.Day())-1)
	default:
		return nil, fmt.Errorf("unknown period")
	}
	const bins = 24
	data := make([]bucket, bins)
	lo, hi := start.Unix(), now.Unix()+1
	width := (hi - lo - 1) / bins
	for i := range data {
		t := lo + int64(i)*width
		data[i].Start = t
		data[i].End = t + width
	}
	data[bins-1].End = hi
	const finished = "json_extract(CAST(data AS TEXT),'$.Finished')"
	rows, err := d.db.Query(`SELECT min(23,(t-?)/?),count(*),sum(state='Sent'),sum(state='Failed'),sum(CASE WHEN state='Sent' THEN output ELSE 0 END) FROM (SELECT `+finished+` AS t,state,output FROM jobs) WHERE t>=? AND t<? GROUP BY 1`, lo, width, lo, hi)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var i int
		var j, s, f, b int64
		if err := rows.Scan(&i, &j, &s, &f, &b); err != nil {
			return nil, err
		}
		data[i].Jobs = j
		data[i].Sent = s
		data[i].Failed = f
		data[i].Bytes = b
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	samples, err := d.db.Query("SELECT min(23,(stamp-?)/?),name,avg(value) FROM usage WHERE stamp>=? AND stamp<? GROUP BY 1,2", lo, width, lo, hi)
	if err != nil {
		return nil, err
	}
	defer samples.Close()
	for samples.Next() {
		var i int
		var name string
		var value float64
		if err := samples.Scan(&i, &name, &value); err != nil {
			return nil, err
		}
		if name == "cpu" {
			data[i].CPU = &value
		} else {
			if data[i].GPUs == nil {
				data[i].GPUs = map[string]float64{}
			}
			data[i].GPUs[name] = value
		}
	}
	return data, samples.Err()
}
