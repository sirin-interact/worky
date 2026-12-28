package protocol

import (
	"encoding/json"
	"os"
	"reflect"
	"testing"
)

func TestRunWireFixtures(t *testing.T) {
	payload, err := os.ReadFile("../../../packages/protocol/testdata/runs.json")
	if err != nil {
		t.Fatal(err)
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(payload, &raw); err != nil {
		t.Fatal(err)
	}
	for method, dst := range map[string]any{
		MethodRunCreate:       new(RunCommand),
		MethodDecisionResolve: new(RunCommand),
		EventRunChanged:       new(RunReceipt),
	} {
		t.Run(method, func(t *testing.T) {
			if err := json.Unmarshal(raw[method], dst); err != nil {
				t.Fatal(err)
			}
			out, err := json.Marshal(dst)
			if err != nil {
				t.Fatal(err)
			}
			var want, got any
			if json.Unmarshal(raw[method], &want) != nil || json.Unmarshal(out, &got) != nil || !reflect.DeepEqual(got, want) {
				t.Fatalf("expected %s, got %s", raw[method], out)
			}
		})
	}
}
