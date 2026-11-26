package intelligence

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/chasedputnam/pyra/internal/indexing"
)

func BenchmarkRepositoryQueryTenThousandFiles(b *testing.B) {
	root := b.TempDir()
	repository, err := NewRepository(root)
	if err != nil {
		b.Fatal(err)
	}
	files := make([]indexing.FileFact, 10_000)
	for i := range files {
		files[i] = indexing.FileFact{Path: fmt.Sprintf("pkg/%05d.go", i), Bytes: int64(i + 1), Symbols: i % 20}
	}
	if err := repository.store.Publish(context.Background(), indexing.Snapshot{Schema: indexing.SchemaVersion, Repository: "benchmark", Revision: "fixed", Provider: "builtin", Files: files}); err != nil {
		b.Fatal(err)
	}
	b.ResetTimer()
	for range b.N {
		result, err := repository.Query(context.Background(), QueryRequest{Operation: OperationQuery, Mode: "path", Text: "pkg/09", Page: Page{Limit: 50}})
		if err != nil || len(result.Items) == 0 {
			b.Fatalf("query: items=%d err=%v", len(result.Items), err)
		}
	}
}

func BenchmarkRepositoryIncrementalRefresh(b *testing.B) {
	root := b.TempDir()
	for i := range 100 {
		path := filepath.Join(root, fmt.Sprintf("file%03d.go", i))
		if err := os.WriteFile(path, []byte(fmt.Sprintf("package fixture\nfunc F%d() {}\n", i)), 0600); err != nil {
			b.Fatal(err)
		}
	}
	repository, err := NewRepository(root)
	if err != nil {
		b.Fatal(err)
	}
	if _, err := repository.Refresh(context.Background(), RefreshRequest{Operation: OperationRefresh, Full: true}); err != nil {
		b.Fatal(err)
	}
	b.ResetTimer()
	for i := range b.N {
		path := "file000.go"
		if err := os.WriteFile(filepath.Join(root, path), []byte(fmt.Sprintf("package fixture\nfunc Changed%d() {}\n", i)), 0600); err != nil {
			b.Fatal(err)
		}
		if _, err := repository.Refresh(context.Background(), RefreshRequest{Operation: OperationRefresh, Paths: []string{path}}); err != nil {
			b.Fatal(err)
		}
	}
}
