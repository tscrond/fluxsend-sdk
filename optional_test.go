package fluxsend

import (
	"encoding/json"
	"testing"
)

func TestOptionalPreservesOmittedNullAndValue(t *testing.T) {
	type request struct {
		Omitted *Optional[int64] `json:"omitted,omitempty"`
		Null    *Optional[int64] `json:"null,omitempty"`
		Value   *Optional[int64] `json:"value,omitempty"`
	}

	raw, err := json.Marshal(request{
		Null:  OptionalNull[int64](),
		Value: OptionalValue[int64](25),
	})
	if err != nil {
		t.Fatal(err)
	}
	if got, want := string(raw), `{"null":null,"value":25}`; got != want {
		t.Fatalf("encoded optional fields = %s, want %s", got, want)
	}

	var decoded struct {
		Null  Optional[int64]  `json:"null"`
		Value *Optional[int64] `json:"value"`
	}
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatal(err)
	}
	if decoded.Null.Value != nil || decoded.Value == nil || decoded.Value.Value == nil || *decoded.Value.Value != 25 {
		t.Fatalf("decoded optional fields = %#v", decoded)
	}
}
