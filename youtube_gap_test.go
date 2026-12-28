package main

import (
	"testing"
	"time"
)

func TestYoutubeGap(t *testing.T) {
	if youtubeDelay(nil) != 2*time.Minute {
		t.Fatal("missing default")
	}
	for s, n := range map[int]int{-1: 120, 3601: 120, 0: 0, 30: 30, 3600: 3600} {
		if youtubeDelay(&s) != time.Duration(n)*time.Second {
			t.Fatal(s)
		}
	}
	now := time.Now()
	if youtubeWait(now, now) != "" || youtubeWait(now.Add(119*time.Second+1), now) != "YouTube cooldown · 2:00" {
		t.Fatal("countdown")
	}
}
func TestDelayPersistence(t *testing.T) {
	dir := t.TempDir()
	for _, n := range []int{45, 0} {
		d := new(dashboard)
		if err := d.openState(dir); err != nil {
			t.Fatal(err)
		}
		d.YouTubeDelay = &n
		if err := d.saveState(); err != nil {
			t.Fatal(err)
		}
		d.db.Close()
		d = new(dashboard)
		if err := d.openState(dir); err != nil || youtubeDelay(d.YouTubeDelay) != time.Duration(n)*time.Second {
			t.Fatal(n, err)
		}
		d.db.Close()
	}
}
