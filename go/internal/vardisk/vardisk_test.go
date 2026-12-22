package vardisk

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
	"time"
)

var now = time.Date(2026, 11, 7, 12, 0, 0, 0, time.UTC)

func write(t *testing.T, dir, name, data string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
}

func read(t *testing.T, dir, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, name))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestCopyKeepsTheBytesAndTheSizeOfASparseDisk(t *testing.T) {
	dir := t.TempDir()
	src, dst := filepath.Join(dir, "src"), filepath.Join(dir, "dst")
	f, err := os.Create(src)
	if err != nil {
		t.Fatal(err)
	}
	// Data at the start, across a block boundary, and in an unaligned last block.
	size := int64(8<<20 + 123)
	for at, s := range map[int64]string{0: "head", block*5 - 2: "across", size - 4: "tail"} {
		if _, err := f.WriteAt([]byte(s), at); err != nil {
			t.Fatal(err)
		}
	}
	f.Close()
	if err := Copy(src, dst); err != nil {
		t.Fatal(err)
	}
	a, _ := os.ReadFile(src)
	b, _ := os.ReadFile(dst)
	if int64(len(b)) != size || !bytes.Equal(a, b) {
		t.Fatalf("the copy differs (%d bytes of %d)", len(b), size)
	}
}

func TestCopyOfAnEmptyDiskIsAsLarge(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "src", "")
	if err := os.Truncate(filepath.Join(dir, "src"), 1<<20); err != nil {
		t.Fatal(err)
	}
	if err := Copy(filepath.Join(dir, "src"), filepath.Join(dir, "dst")); err != nil {
		t.Fatal(err)
	}
	if st, _ := os.Stat(filepath.Join(dir, "dst")); st.Size() != 1<<20 {
		t.Fatalf("size %d", st.Size())
	}
}

func TestRestoreSwapsTheDisks(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, disk, "written by a")
	if err := Backup(dir, "a", now); err != nil {
		t.Fatal(err)
	}
	write(t, dir, disk, "migrated by b")
	i, err := Restore(dir)
	if err != nil || i.Image != "a" || i.Taken != "2026-11-07T12:00:00Z" {
		t.Fatalf("Restore = %+v, %v", i, err)
	}
	if read(t, dir, disk) != "written by a" || read(t, dir, replaced) != "migrated by b" {
		t.Fatal("the disks were not swapped")
	}
	if _, ok := Read(dir); ok {
		t.Fatal("the copy is the disk now, and must not be offered again")
	}
}

func TestRestoreWithoutACopyLeavesTheDisk(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, disk, "x")
	if _, err := Restore(dir); err == nil {
		t.Fatal("want an error")
	}
	if read(t, dir, disk) != "x" {
		t.Fatal("the disk was touched")
	}
}

func TestAFailedBackupKeepsThePreviousOne(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, disk, "a")
	if err := Backup(dir, "a", now); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(dir, disk)); err != nil {
		t.Fatal(err)
	}
	if err := Backup(dir, "b", now); err == nil {
		t.Fatal("want an error: there is no disk to copy")
	}
	if i, ok := Read(dir); !ok || i.Image != "a" || read(t, dir, backup) != "a" {
		t.Fatalf("the previous copy is gone: %+v, %v", i, ok)
	}
}

func TestOnlyAChangeOfImageNeedsABackup(t *testing.T) {
	if (State{}).NeedsBackup("a") {
		t.Fatal("a new machine has no state to keep")
	}
	s := State{}.Starting("a").Up("a")
	if s.NeedsBackup("a") {
		t.Fatal("the same image again changes nothing")
	}
	if !s.NeedsBackup("b") {
		t.Fatal("another image may migrate /var")
	}
}

func TestAnUpdateAfterAFailedOneKeepsTheGoodCopy(t *testing.T) {
	s := State{}.Starting("a").Up("a").Starting("b") // b does not come up
	if s.NeedsBackup("c") {
		t.Fatal("a copy now would replace a's state with what b left")
	}
	s = s.Starting("c").Up("c")
	if !s.NeedsBackup("d") {
		t.Fatal("c came up, so its state is the one to keep next")
	}
}
