package intelligence

import (
	"encoding/json"
	"errors"
	"testing"
)

func TestContractEnumsUseStableJSONValues(t *testing.T) {
	value := struct {
		Authority AuthorityLabel `json:"authority"`
		Freshness Freshness      `json:"freshness"`
		Evidence  EvidenceKind   `json:"evidence"`
		Operation Operation      `json:"operation"`
	}{AuthorityAcceptedCanon, FreshnessStale, EvidenceStructural, OperationQuery}
	got, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	want := `{"authority":"accepted_canon","freshness":"stale","evidence":"structural","operation":"query"}`
	if string(got) != want {
		t.Fatalf("stable contract JSON = %s, want %s", got, want)
	}
}

func TestContractErrorsExposeCodeAndSupportSentinels(t *testing.T) {
	e := NewError("index_locked", OperationQuery, ErrLocked, "query blocked: %s", "locked")
	if e.Error() != "query blocked: locked" {
		t.Fatalf("error message = %q", e.Error())
	}
	if !errors.Is(e, ErrLocked) && !errors.Is(e, &Error{Code: "index_locked"}) {
		t.Fatal("typed error did not preserve its cause or stable code")
	}
	got, err := json.Marshal(e)
	if err != nil {
		t.Fatal(err)
	}
	want := `{"code":"index_locked","message":"query blocked: locked","operation":"query"}`
	if string(got) != want {
		t.Fatalf("error JSON = %s, want %s", got, want)
	}
}

func TestContractRequestsRoundTripTaggedOperation(t *testing.T) {
	in := QueryRequest{Operation: OperationQuery, Mode: "hybrid", Text: "router", Page: Page{Limit: 20}, Limits: Limits{MaxResults: 100}}
	data, err := json.Marshal(in)
	if err != nil {
		t.Fatal(err)
	}
	var out QueryRequest
	if err := json.Unmarshal(data, &out); err != nil {
		t.Fatal(err)
	}
	if out.Operation != OperationQuery || out.Mode != "hybrid" || out.Page.Limit != 20 || out.Limits.MaxResults != 100 {
		t.Fatalf("round trip lost tagged request: %+v", out)
	}
}
