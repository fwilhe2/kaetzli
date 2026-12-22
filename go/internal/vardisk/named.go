package vardisk

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// Named copies, taken by hand, are snapshots/<name>/ with the disk and an info.json. Any
// number of them, and nothing but Delete removes one.

func named(dir, name string) string { return filepath.Join(dir, "snapshots", name) }

// Save copies the disk in dir, of a machine that is not running, as name.
func Save(dir, name, image string, now time.Time) error {
	to := named(dir, name)
	if _, err := os.Stat(to); err == nil {
		return fmt.Errorf("there is a snapshot '%s' already", name)
	}
	return Import(filepath.Join(dir, disk), dir, name, Info{Image: image, Taken: now.UTC().Format(time.RFC3339)})
}

// Import makes the disk at src the named copy name of dir.
func Import(src, dir, name string, i Info) error {
	tmp := named(dir, "."+name+".tmp")
	if err := os.RemoveAll(tmp); err != nil {
		return err
	}
	if err := os.MkdirAll(tmp, 0o700); err != nil {
		return err
	}
	b, err := json.Marshal(i)
	if err == nil {
		err = Copy(src, filepath.Join(tmp, disk))
	}
	if err == nil {
		err = os.WriteFile(filepath.Join(tmp, "info.json"), append(b, '\n'), 0o644)
	}
	if err == nil {
		err = os.Rename(tmp, named(dir, name))
	}
	if err != nil {
		return errors.Join(err, os.RemoveAll(tmp))
	}
	return nil
}

// Named are the names of dir's copies, sorted, and what each is.
func Named(dir string) ([]string, map[string]Info) {
	entries, _ := os.ReadDir(filepath.Join(dir, "snapshots")) // sorted
	var names []string
	infos := map[string]Info{}
	for _, e := range entries {
		var i Info
		b, err := os.ReadFile(filepath.Join(named(dir, e.Name()), "info.json"))
		if err != nil || json.Unmarshal(b, &i) != nil || e.Name()[0] == '.' {
			continue
		}
		names, infos[e.Name()] = append(names, e.Name()), i
	}
	return names, infos
}

// Load makes a copy of the named one the machine's disk, in place of the one it has.
func Load(dir, name string) (Info, error) {
	_, infos := Named(dir)
	i, ok := infos[name]
	if !ok {
		return Info{}, fmt.Errorf("there is no snapshot '%s'", name)
	}
	tmp := filepath.Join(dir, disk+".restore")
	if err := Copy(filepath.Join(named(dir, name), disk), tmp); err != nil {
		return Info{}, errors.Join(err, os.Remove(tmp))
	}
	return i, os.Rename(tmp, filepath.Join(dir, disk))
}

// Delete removes the named copy.
func Delete(dir, name string) error {
	if _, infos := Named(dir); infos[name] == (Info{}) {
		return fmt.Errorf("there is no snapshot '%s'", name)
	}
	return os.RemoveAll(named(dir, name))
}
