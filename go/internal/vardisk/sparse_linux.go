package vardisk

import (
	"errors"
	"os"
	"syscall"
)

const (
	ficlone  = 0x40049409 // FICLONE, _IOW(0x94, 9, int) in linux/fs.h
	seekData = 3          // SEEK_DATA, unistd.h
)

func clone(dst, src *os.File) error {
	if _, _, e := syscall.Syscall(syscall.SYS_IOCTL, dst.Fd(), ficlone, src.Fd()); e != 0 {
		return e
	}
	return nil
}

// nextData is the first offset from at on that may hold data, or size when none does.
func nextData(f *os.File, at, size int64) int64 {
	n, err := f.Seek(at, seekData)
	if errors.Is(err, syscall.ENXIO) {
		return size
	}
	if err != nil {
		return at // a filesystem that cannot say: read it all
	}
	return n
}
