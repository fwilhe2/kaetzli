// Package vardisk keeps a copy of a machine's /var disk from before an update, so that
// going back to the older image goes back to state that image wrote. Newer software may
// migrate what is in /var (podman's database, etcd, the kubelet's checkpoints), and an
// older image may not read it afterwards.
//
// There is one copy, var.img.backup, and var.img.backup.json says which image's state it
// is. Restore swaps rather than overwrites: the disk it replaces becomes var.img.replaced.
package vardisk

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"
)

const (
	disk     = "var.img"
	backup   = "var.img.backup"
	replaced = "var.img.replaced"
)

// Info describes the copy.
type Info struct {
	Image string `json:"image"` // the image that last came up on it, as State.Image
	Taken string `json:"taken"` // UTC, RFC 3339
}

// State is what a machine remembers about its /var, in its config.json.
type State struct {
	Image string `json:"image,omitempty"` // the last image that came up on /var
	Tried string `json:"tried,omitempty"` // another one, started since, that has not
	Saved bool   `json:"saved,omitempty"` // the copy is Image's state, from before Tried
}

// NeedsBackup says whether starting image has to copy /var first: it changes the image,
// and /var is as the last good one left it. After a start that did not come up it is not,
// and the copy made before that start is the one to keep.
func (s State) NeedsBackup(image string) bool {
	return s.Image != "" && s.Image != image && s.Tried == ""
}

// Starting records that image is about to be given /var.
func (s State) Starting(image string) State {
	if s.Image != "" && s.Image != image {
		s.Tried = image
	}
	return s
}

// Up records that image came up on it.
func (s State) Up(image string) State { return State{Image: image} }

// Read is the copy in dir, if there is one.
func Read(dir string) (Info, bool) {
	var i Info
	b, err := os.ReadFile(filepath.Join(dir, backup+".json"))
	if err != nil || json.Unmarshal(b, &i) != nil {
		return Info{}, false
	}
	if _, err := os.Stat(filepath.Join(dir, backup)); err != nil {
		return Info{}, false
	}
	return i, true
}

// Backup copies the disk in dir, of a machine that is not running, as the state of image.
// It replaces the previous copy, and only once the new one is complete.
func Backup(dir, image string, now time.Time) error {
	tmp := filepath.Join(dir, backup+".tmp")
	if err := Copy(filepath.Join(dir, disk), tmp); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	b, err := json.Marshal(Info{Image: image, Taken: now.UTC().Format(time.RFC3339)})
	if err != nil {
		return err
	}
	// The description goes first and comes back last: a copy without one is not offered.
	info := filepath.Join(dir, backup+".json")
	if err := os.Remove(info); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := os.Rename(tmp, filepath.Join(dir, backup)); err != nil {
		return err
	}
	return os.WriteFile(info, append(b, '\n'), 0o644)
}

// Restore makes the copy the machine's disk again, and what was the disk var.img.replaced.
func Restore(dir string) (Info, error) {
	i, ok := Read(dir)
	if !ok {
		return Info{}, errors.New("there is no copy of /var from before an update")
	}
	at := func(name string) string { return filepath.Join(dir, name) }
	if err := os.Rename(at(disk), at(replaced)); err != nil {
		return Info{}, err
	}
	if err := os.Rename(at(backup), at(disk)); err != nil {
		return Info{}, errors.Join(err, os.Rename(at(replaced), at(disk)))
	}
	return i, os.Remove(at(backup + ".json"))
}

const block = 64 << 10

// Copy makes dst a copy of the sparse file src: a clone sharing its blocks where the
// filesystem can (btrfs, XFS), and otherwise only the blocks that hold anything.
func Copy(src, dst string) (err error) {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	st, err := in.Stat()
	if err != nil {
		return err
	}
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, out.Close()) }()
	if clone(out, in) == nil {
		return nil
	}
	if err := out.Truncate(st.Size()); err != nil {
		return err
	}
	buf := make([]byte, block)
	for at := int64(0); at < st.Size(); {
		if at = nextData(in, at, st.Size()); at >= st.Size() {
			break
		}
		n, err := in.ReadAt(buf[:min(block, st.Size()-at)], at)
		if n == 0 && err != nil {
			if errors.Is(err, io.EOF) {
				err = fmt.Errorf("%s got shorter while it was copied", src)
			}
			return err
		}
		if !zero(buf[:n]) {
			if _, err := out.WriteAt(buf[:n], at); err != nil {
				return err
			}
		}
		at += int64(n)
	}
	return out.Sync()
}

func zero(b []byte) bool {
	for _, c := range b {
		if c != 0 {
			return false
		}
	}
	return true
}
