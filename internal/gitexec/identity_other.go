//go:build !(darwin || freebsd || netbsd || openbsd || dragonfly || linux)

package gitexec

import "os"

// changeTimeAndInode is unavailable here, so the cache key falls back to the
// size and modification time.
func changeTimeAndInode(os.FileInfo) (int64, uint64) { return 0, 0 }
