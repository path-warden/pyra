package changerisk

import (
	"math"
	"testing"
)

func iptr(n int) *int { return &n }

func TestScoreChange_BoundedAndMonotonicForChangeSize(t *testing.T) {
	small := ScoreChange(ChangeFeatures{LA: 5, LD: 1, NF: 1, ND: 1, NS: 1, Exp: iptr(5)})
	large := ScoreChange(ChangeFeatures{LA: 500, LD: 300, NF: 20, ND: 8, NS: 4, Entropy: 3.5, Exp: iptr(5)})
	for _, result := range []ChangeRisk{small, large} {
		if result.Score < 0 || result.Score > 10 || result.Probability < 0 || result.Probability > 1 {
			t.Fatalf("score outside documented bounds: %+v", result)
		}
	}
	if large.Score <= small.Score {
		t.Fatalf("large diffuse change score %.1f <= small change score %.1f", large.Score, small.Score)
	}
}

func TestScoreChange_ExperienceReducesOtherwiseEqualRisk(t *testing.T) {
	novice := ScoreChange(ChangeFeatures{LA: 40, LD: 10, NF: 3, ND: 2, NS: 2, Exp: iptr(0)})
	experienced := ScoreChange(ChangeFeatures{LA: 40, LD: 10, NF: 3, ND: 2, NS: 2, Exp: iptr(100)})
	if experienced.Score >= novice.Score {
		t.Fatalf("experienced score %.1f >= novice score %.1f", experienced.Score, novice.Score)
	}
}

func TestScoreChange_Deterministic(t *testing.T) {
	f := ChangeFeatures{LA: 42, LD: 7, NF: 3, ND: 2, NS: 2, Entropy: 1.5, Exp: iptr(50)}
	first := ScoreChange(f)
	for i := 0; i < 5; i++ {
		got := ScoreChange(f)
		if got.Score != first.Score || got.Probability != first.Probability {
			t.Fatalf("nondeterministic: %v vs %v", got, first)
		}
	}
}

func TestScoreChange_UnknownExpIsNeutral(t *testing.T) {
	base := ChangeFeatures{LA: 10, LD: 2, NF: 1, ND: 1, NS: 1, Entropy: 0.0, Exp: nil}
	r := ScoreChange(base)
	var expDriver *RiskDriver
	for i := range r.Drivers {
		if r.Drivers[i].Feature == "exp" {
			expDriver = &r.Drivers[i]
		}
	}
	if expDriver == nil {
		t.Fatal("no exp driver")
	}
	if expDriver.Known {
		t.Error("exp driver should be Known=false when Exp is nil")
	}
	if expDriver.Contribution != 0 {
		t.Errorf("unknown exp should contribute 0, got %v", expDriver.Contribution)
	}
}

func TestTopDrivers_SortedByAbsContribution(t *testing.T) {
	// Large diffuse change: la should dominate.
	r := ScoreChange(ChangeFeatures{LA: 500, LD: 300, NF: 20, ND: 8, NS: 4, Entropy: 3.5, Exp: iptr(1)})
	top := r.TopDrivers()
	for i := 1; i < len(top); i++ {
		if math.Abs(top[i-1].Contribution) < math.Abs(top[i].Contribution) {
			t.Fatalf("drivers not sorted by |contribution|: %+v", top)
		}
	}
	if top[0].Feature != "la" {
		t.Errorf("top driver = %q, want la", top[0].Feature)
	}
}
