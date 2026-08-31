package security

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func BenchmarkScanOneThousandFiles(b *testing.B) {
	root := b.TempDir()
	for i := range 1_000 {
		content := []byte("ordinary fixture content\n")
		if i == 999 {
			content = []byte("token=ghp_ABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789\n")
		}
		if err := os.WriteFile(filepath.Join(root, fmt.Sprintf("file-%04d.txt", i)), content, 0600); err != nil {
			b.Fatal(err)
		}
	}
	b.ResetTimer()
	for range b.N {
		result, err := Scan(context.Background(), Config{Root: root, MaxFiles: 1_000, Concurrency: 4})
		if err != nil || len(result.Findings) != 1 {
			b.Fatalf("findings=%d err=%v", len(result.Findings), err)
		}
	}
}
