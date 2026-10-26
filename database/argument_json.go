package database

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"time"
)

type argumentJSON Argument

// Integer components preserve instants outside RFC3339's four-digit years.
type timestampJSON struct {
	Seconds     *int64 `json:"seconds"`
	Nanoseconds *int32 `json:"nanoseconds"`
}

type argumentWire struct {
	argumentJSON
	Timestamp *timestampJSON `json:",omitempty"`
}

// MarshalJSON encodes timestamps as Unix seconds and nanoseconds. Zero time
// remains omitted, with Kind distinguishing a present timestamp from NULL.
func (a Argument) MarshalJSON() ([]byte, error) {
	wire := argumentWire{argumentJSON: argumentJSON(a)}
	if !a.Timestamp.IsZero() {
		seconds, nanos := a.Timestamp.Unix(), int32(a.Timestamp.Nanosecond())
		wire.Timestamp = &timestampJSON{Seconds: &seconds, Nanoseconds: &nanos}
	}
	return json.Marshal(wire)
}

// UnmarshalJSON preserves closed argument fields, including inside timestamps.
func (a *Argument) UnmarshalJSON(data []byte) error {
	wire := argumentWire{argumentJSON: argumentJSON(*a)}
	wire.Bytes = slices.Clone(a.Bytes)
	if a.FromInput != nil {
		ref := *a.FromInput
		wire.FromInput = &ref
	}
	if a.FromResult != nil {
		ref := *a.FromResult
		wire.FromResult = &ref
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&wire); err != nil {
		return err
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		return fmt.Errorf("database: invalid argument JSON suffix")
	}
	if stamp := wire.Timestamp; stamp != nil {
		if stamp.Seconds == nil || stamp.Nanoseconds == nil || *stamp.Nanoseconds < 0 || *stamp.Nanoseconds >= 1e9 {
			return fmt.Errorf("database: invalid timestamp components")
		}
		wire.argumentJSON.Timestamp = time.Unix(*stamp.Seconds, int64(*stamp.Nanoseconds)).UTC()
	}
	*a = Argument(wire.argumentJSON)
	return nil
}
