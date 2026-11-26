//go:build darwin || freebsd || netbsd || openbsd || dragonfly

package gitexec

import (
	"os"
	"syscall"
)

// changeTimeAndInode reads the status-change time and inode, which os.FileInfo
// does not expose.
func changeTimeAndInode(fi os.FileInfo) (int64, uint64) {
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, 0
	}
	return st.Ctimespec.Nano(), uint64(st.Ino)
}
