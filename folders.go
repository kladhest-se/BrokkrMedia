package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"regexp"
)

var probeID = regexp.MustCompile("^[A-Z2-7]{26}$")

func probeFolder(dir, id string) bool {
	if !probeID.MatchString(id) {
		return false
	}
	root, e := os.OpenRoot(dir)
	if e != nil {
		return false
	}
	defer root.Close()
	st, e := root.Lstat(".probe-" + id)
	if e != nil || !st.Mode().IsRegular() || st.Size() != int64(len(id)) {
		return false
	}
	b, e := root.ReadFile(".probe-" + id)
	if e != nil || string(b) != id {
		return false
	}
	name := ".test-" + rand.Text()
	f, e := root.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if e != nil {
		return false
	}
	f.Close()
	return root.Remove(name) == nil
}

type cancellable struct {
	ctx context.Context
	r   io.Reader
}

func (c cancellable) Read(b []byte) (int, error) {
	if e := c.ctx.Err(); e != nil {
		return 0, e
	}
	return c.r.Read(b)
}
func (w *Worker) publish(ctx context.Context, src *os.File, dir string, send func(result), res result) error {
	failed := errors.New("Cannot publish verified MP4 to finished folder")
	root, e := os.OpenRoot(dir)
	if e != nil {
		return failed
	}
	defer root.Close()
	name := "brokkr-" + rand.Text() + ".mp4"
	tmp := "." + name + ".part"
	f, e := root.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if e != nil {
		return failed
	}
	defer root.Remove(tmp)
	h := sha256.New()
	n, e := io.Copy(io.MultiWriter(f, h), cancellable{ctx, src})
	if e == nil {
		e = f.Sync()
	}
	if e == nil {
		gid, _, mode, err := w.ui.Permissions.resolve()
		if err == nil {
			err = setMode(f, gid, mode)
		}
		if err != nil {
			f.Close()
			return err
		}
	}
	if f.Close() != nil || e != nil || n == 0 || ctx.Err() != nil || root.Rename(tmp, name) != nil {
		return failed
	}
	res.State = "Ready"
	res.File = name
	res.Size = n
	res.Digest = hex.EncodeToString(h.Sum(nil))
	send(res)
	return nil
}
