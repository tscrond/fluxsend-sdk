package reference

import (
	"bytes"
	"encoding/json"
)

// Optional preserves the difference between an omitted field and an explicit null.
type Optional[T any] struct {
	Value *T
}

// OptionalValue sends a non-null value.
func OptionalValue[T any](value T) *Optional[T] {
	return &Optional[T]{Value: &value}
}

// OptionalNull sends an explicit JSON null.
func OptionalNull[T any]() *Optional[T] {
	return &Optional[T]{}
}

func (o Optional[T]) MarshalJSON() ([]byte, error) {
	if o.Value == nil {
		return []byte("null"), nil
	}
	return json.Marshal(*o.Value)
}

func (o *Optional[T]) UnmarshalJSON(data []byte) error {
	if bytes.Equal(bytes.TrimSpace(data), []byte("null")) {
		o.Value = nil
		return nil
	}
	var value T
	if err := json.Unmarshal(data, &value); err != nil {
		return err
	}
	o.Value = &value
	return nil
}
