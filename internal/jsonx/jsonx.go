// Package jsonx: JSON helpers – atomic writes, reading with exact numbers, canonical form
// for signatures and lenient conversion of input from the web UI.
package jsonx

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// Map: a JSON object with arbitrary content (numbers as json.Number).
type Map = map[string]any

// Decode reads JSON; numbers stay json.Number (exact, as written).
func Decode(data []byte, v any) error {
	d := json.NewDecoder(bytes.NewReader(data))
	d.UseNumber()
	return d.Decode(v)
}

// ReadFile reads a JSON file into v.
func ReadFile(path string, v any) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	return Decode(b, v)
}

// Marshal without HTML escaping (<, >, & stay readable).
func Marshal(v any) ([]byte, error) {
	var buf bytes.Buffer
	e := json.NewEncoder(&buf)
	e.SetEscapeHTML(false)
	if err := e.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimRight(buf.Bytes(), "\n"), nil
}

// MarshalIndent like Marshal, indented.
func MarshalIndent(v any) ([]byte, error) {
	var buf bytes.Buffer
	e := json.NewEncoder(&buf)
	e.SetEscapeHTML(false)
	e.SetIndent("", "  ")
	if err := e.Encode(v); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// WriteAtomic writes v as JSON via a temporary file (never half written).
// The temporary file starts with "." and ends in ".tmp" – Syncthing ignores it.
func WriteAtomic(path string, v any, perm os.FileMode) error {
	return write(path, v, perm, false)
}

// WriteDurable like WriteAtomic, but the content has reached the disk before it replaces the old
// file: for files whose loss in a power cut would hurt (without it they can end up empty).
func WriteDurable(path string, v any, perm os.FileMode) error {
	return write(path, v, perm, true)
}

func write(path string, v any, perm os.FileMode, sync bool) error {
	b, err := MarshalIndent(v)
	if err != nil {
		return err
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp := filepath.Join(dir, "."+filepath.Base(path)+".tmp")
	if err := writeFile(tmp, b, perm, sync); err != nil {
		return err
	}
	if err := os.Chmod(tmp, perm); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func writeFile(path string, b []byte, perm os.FileMode, sync bool) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, perm)
	if err != nil {
		return err
	}
	_, err = f.Write(b)
	if err == nil && sync {
		err = f.Sync()
	}
	if e := f.Close(); err == nil {
		err = e
	}
	return err
}

// ToMap converts a value (struct) into a generic JSON object.
func ToMap(v any) (Map, error) {
	b, err := Marshal(v)
	if err != nil {
		return nil, err
	}
	var m Map
	if err := Decode(b, &m); err != nil {
		return nil, err
	}
	return m, nil
}

// Convert converts via JSON from one form into another (e.g. Map -> struct).
func Convert(from, to any) error {
	b, err := Marshal(from)
	if err != nil {
		return err
	}
	return Decode(b, to)
}

// Clone: deep copy via JSON.
func Clone[T any](v T) T {
	var out T
	if err := Convert(v, &out); err != nil {
		return v
	}
	return out
}

// Canonical: sorted keys, no whitespace, without "sig" – the basis of the signature.
func Canonical(doc Map) ([]byte, error) {
	m := make(Map, len(doc))
	for k, v := range doc {
		if k != "sig" {
			m[k] = v
		}
	}
	return Marshal(m)
}

// Float: lenient number from input (number, number as text, bool, nil -> 0).
func Float(v any) (float64, error) {
	switch x := v.(type) {
	case nil:
		return 0, nil
	case float64:
		return x, nil
	case float32:
		return float64(x), nil
	case int:
		return float64(x), nil
	case int64:
		return float64(x), nil
	case json.Number:
		return strconv.ParseFloat(string(x), 64)
	case string:
		s := strings.TrimSpace(x)
		if s == "" {
			return 0, nil
		}
		f, err := strconv.ParseFloat(s, 64)
		if err != nil {
			return 0, fmt.Errorf("not a number: %q", x)
		}
		return f, nil
	case bool:
		if x {
			return 1, nil
		}
		return 0, nil
	}
	return 0, fmt.Errorf("not a number: %v", v)
}

// Int: integer (fractional digits are truncated like int() in Python).
func Int(v any) (int, error) {
	f, err := Float(v)
	if err != nil {
		return 0, err
	}
	if math.IsNaN(f) || math.IsInf(f, 0) {
		return 0, fmt.Errorf("not a number: %v", v)
	}
	return int(f), nil
}

// Truthy: truth value like in Python (empty, 0, false, nil = false).
func Truthy(v any) bool {
	switch x := v.(type) {
	case nil:
		return false
	case bool:
		return x
	case string:
		return x != ""
	case json.Number:
		f, _ := x.Float64()
		return f != 0
	case float64:
		return x != 0
	case int:
		return x != 0
	case []any:
		return len(x) > 0
	case Map:
		return len(x) > 0
	}
	return true
}

// Str: text from any value ("" for nil).
func Str(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	case json.Number:
		return string(x)
	}
	return fmt.Sprint(v)
}

// Round to n decimal places.
func Round(f float64, n int) float64 {
	p := math.Pow(10, float64(n))
	return math.Round(f*p) / p
}
