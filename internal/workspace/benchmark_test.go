package workspace

import (
	"context"
	"fmt"
	"testing"

	"github.com/chasedputnam/pyra/internal/intelligence"
)

func BenchmarkFederatedQueryThirtyTwoRepositories(b *testing.B) {
	members := make([]Member, 32)
	for i := range members {
		members[i] = Member{Config: RepositoryConfig{Identity: RepositoryIdentity{Name: fmt.Sprintf("repo-%02d", i)}}, Backend: &testRepo{}}
	}
	federation := Federation{Members: members, Concurrency: 4}
	b.ResetTimer()
	for range b.N {
		report := federation.Query(context.Background(), intelligence.QueryRequest{Operation: intelligence.OperationQuery, Mode: "search", Text: "fixture"})
		if len(report.Failures) != 0 || len(report.Items) != len(members) {
			b.Fatalf("items=%d failures=%d", len(report.Items), len(report.Failures))
		}
	}
}
