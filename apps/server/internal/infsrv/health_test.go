package infsrv

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/KevinBonnoron/sirene/apps/server/internal/inference"
	"github.com/pocketbase/pocketbase/core"
)

func storedHealth(t *testing.T, info inference.HealthInfo) *core.Record {
	t.Helper()
	raw, err := json.Marshal(healthRecord(time.Now(), "online", "", info))
	if err != nil {
		t.Fatal(err)
	}
	col := core.NewBaseCollection("inference_servers")
	col.Fields.Add(&core.JSONField{Name: "lastHealth"})
	rec := core.NewRecord(col)
	rec.Set("lastHealth", string(raw))
	return rec
}

func TestHealthKeepsEmptyAndUnknownBackendsApart(t *testing.T) {
	for _, tc := range []struct {
		name     string
		backends []string
		wantNil  bool
	}{
		{"legacy worker", nil, true},
		{"worker running nothing", []string{}, false},
		{"worker with backends", []string{"piper"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := lastKnown(storedHealth(t, inference.HealthInfo{Device: "cpu", Backends: tc.backends})).Backends
			if (got == nil) != tc.wantNil || len(got) != len(tc.backends) {
				t.Fatalf("backends after storage = %#v, want %#v", got, tc.backends)
			}
		})
	}
}
