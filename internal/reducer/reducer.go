// Package reducer implements deterministic typed shared-state reducers for Organon runs.
package reducer

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"reflect"
	"slices"
)

const (
	// ReducerReplace overwrites a key, rejecting unserialized concurrent writes.
	ReducerReplace = "replace"
	// ReducerLastWriteVersioned resolves writes deterministically by (event_seq, node_id).
	ReducerLastWriteVersioned = "last_write_versioned"
	// ReducerAppend appends elements to an ordered slice.
	ReducerAppend = "append"
	// ReducerSetUnion merges values into a deduplicated, canonically sorted slice.
	ReducerSetUnion = "set_union"
	// ReducerMergeMap merges top-level keys of a JSON object with configurable conflict handling.
	ReducerMergeMap = "merge_map"
	// ReducerCounterAdd adds numeric deltas atomically.
	ReducerCounterAdd = "counter_add"
	// ReducerMax retains the monotonic maximum numeric value.
	ReducerMax = "max"
	// ReducerMin retains the monotonic minimum numeric value.
	ReducerMin = "min"

	// ConflictError rejects colliding keys in merge_map.
	ConflictError = "error"
	// ConflictLWW overwrites colliding keys in merge_map.
	ConflictLWW = "lww"
)

var (
	// ErrInvalidSchema indicates an invalid state_schema definition, undeclared key, or type mismatch.
	ErrInvalidSchema = errors.New("invalid state schema")
	// ErrStateConflict indicates a deterministic reducer write conflict (e.g. replace or merge_map).
	ErrStateConflict = errors.New("state reducer conflict")
)

// KeySchema defines the type, reducer, conflict mode, and default value for a top-level state key.
type KeySchema struct {
	Type         string     `json:"type,omitempty"`
	Reducer      string     `json:"reducer"`
	Conflict     string     `json:"conflict,omitempty"`
	Default      any        `json:"default,omitempty"`
	ValueReducer *KeySchema `json:"value_reducer,omitempty"`
}

// Schema maps top-level state keys to their reducer definitions.
type Schema map[string]KeySchema

// WriteVersion identifies the deterministic ordering coordinate of a state write.
type WriteVersion struct {
	EventSeq int64  `json:"event_seq"`
	NodeID   string `json:"node_id"`
}

// ApplyOptions configures reducer application behavior.
type ApplyOptions struct {
	StrictState     bool
	Version         WriteVersion
	LastVersions    map[string]WriteVersion
	ReplaceConflict map[string]bool
}

// Validate checks that every key definition in the schema is well-formed.
func Validate(schema Schema) error {
	for key, spec := range schema {
		if key == "" {
			return fmt.Errorf("%w: empty state key name", ErrInvalidSchema)
		}
		if err := validateKeySchema(key, spec); err != nil {
			return err
		}
	}
	return nil
}

func validateKeySchema(key string, spec KeySchema) error {
	switch spec.Reducer {
	case ReducerReplace, ReducerLastWriteVersioned, ReducerAppend, ReducerSetUnion,
		ReducerMergeMap, ReducerCounterAdd, ReducerMax, ReducerMin:
	default:
		return fmt.Errorf("%w: key %q has unsupported reducer %q", ErrInvalidSchema, key, spec.Reducer)
	}

	switch spec.Type {
	case "", "any", "string", "integer", "number", "boolean", "array", "object":
	default:
		return fmt.Errorf("%w: key %q has unsupported type %q", ErrInvalidSchema, key, spec.Type)
	}

	switch spec.Reducer {
	case ReducerAppend, ReducerSetUnion:
		if spec.Type != "" && spec.Type != "array" && spec.Type != "any" {
			return fmt.Errorf("%w: key %q with reducer %q requires array type, got %q", ErrInvalidSchema, key, spec.Reducer, spec.Type)
		}
	case ReducerMergeMap:
		if spec.Type != "" && spec.Type != "object" && spec.Type != "any" {
			return fmt.Errorf("%w: key %q with reducer %q requires object type, got %q", ErrInvalidSchema, key, spec.Reducer, spec.Type)
		}
		switch spec.Conflict {
		case "", ConflictError, ConflictLWW:
		default:
			return fmt.Errorf("%w: key %q has unsupported merge_map conflict policy %q", ErrInvalidSchema, key, spec.Conflict)
		}
		if spec.ValueReducer != nil {
			if err := validateKeySchema(key+".*", *spec.ValueReducer); err != nil {
				return err
			}
		}
	case ReducerCounterAdd, ReducerMax, ReducerMin:
		if spec.Type != "" && spec.Type != "integer" && spec.Type != "number" && spec.Type != "any" {
			return fmt.Errorf("%w: key %q with reducer %q requires integer or number type, got %q", ErrInvalidSchema, key, spec.Reducer, spec.Type)
		}
	}

	if spec.Default != nil {
		if err := checkValueType(key, spec.Type, spec.Default); err != nil {
			return err
		}
	}
	return nil
}

// InitState constructs the initial run state from schema defaults and optional initialState overrides.
func InitState(schema Schema, initialState map[string]any, strictState bool) (map[string]any, error) {
	if err := Validate(schema); err != nil {
		return nil, err
	}

	state := make(map[string]any, len(schema))
	for k, spec := range schema {
		if spec.Default != nil {
			state[k] = DeepClone(spec.Default)
			continue
		}
		switch spec.Reducer {
		case ReducerAppend, ReducerSetUnion:
			state[k] = []any{}
		case ReducerMergeMap:
			state[k] = map[string]any{}
		case ReducerCounterAdd:
			if spec.Type == "number" {
				state[k] = float64(0)
			} else {
				state[k] = int64(0)
			}
		default:
			state[k] = nil
		}
	}

	for k, val := range initialState {
		spec, declared := schema[k]
		if !declared {
			if strictState {
				return nil, fmt.Errorf("%w: undeclared initial state key %q (strict_state=true)", ErrInvalidSchema, k)
			}
			state[k] = DeepClone(val)
			continue
		}
		if val != nil {
			if err := checkValueType(k, spec.Type, val); err != nil {
				return nil, err
			}
		}
		if spec.Reducer == ReducerSetUnion && val != nil {
			arr, err := toAnySlice(val)
			if err != nil {
				return nil, fmt.Errorf("%w: key %q requires array value", ErrInvalidSchema, k)
			}
			state[k] = canonicalSetUnion(nil, arr)
		} else {
			state[k] = DeepClone(val)
		}
	}

	return state, nil
}

// Apply merges updates into current according to schema and opts, returning a new state map
// and updated version tracking without mutating current.
func Apply(schema Schema, current, updates map[string]any, opts ApplyOptions) (map[string]any, map[string]WriteVersion, error) {
	next := cloneMap(current)
	versions := make(map[string]WriteVersion, len(opts.LastVersions)+len(updates))
	for k, v := range opts.LastVersions {
		versions[k] = v
	}

	if len(updates) == 0 {
		return next, versions, nil
	}

	keys := make([]string, 0, len(updates))
	for k := range updates {
		keys = append(keys, k)
	}
	slices.Sort(keys)

	for _, key := range keys {
		delta := updates[key]
		spec, declared := schema[key]
		if !declared {
			if opts.StrictState {
				return nil, nil, fmt.Errorf("%w: undeclared state key %q (strict_state=true)", ErrInvalidSchema, key)
			}
			spec = KeySchema{Type: "any", Reducer: ReducerLastWriteVersioned}
		}

		updated, applied, err := applyKey(key, spec, next[key], delta, opts, versions[key])
		if err != nil {
			return nil, nil, err
		}
		next[key] = updated
		if applied {
			versions[key] = opts.Version
		}
	}

	return next, versions, nil
}

func applyKey(key string, spec KeySchema, cur, delta any, opts ApplyOptions, prevVer WriteVersion) (any, bool, error) {
	switch spec.Reducer {
	case ReducerReplace:
		if opts.ReplaceConflict[key] {
			return nil, false, fmt.Errorf("%w: concurrent replace conflict on key %q", ErrStateConflict, key)
		}
		if delta != nil {
			if err := checkValueType(key, spec.Type, delta); err != nil {
				return nil, false, err
			}
		}
		return DeepClone(delta), true, nil

	case ReducerLastWriteVersioned:
		if delta != nil {
			if err := checkValueType(key, spec.Type, delta); err != nil {
				return nil, false, err
			}
		}
		if prevVer.EventSeq != 0 && compareVersion(opts.Version, prevVer) < 0 {
			return cur, false, nil
		}
		return DeepClone(delta), true, nil

	case ReducerAppend:
		curSlice, err := existingSlice(key, cur)
		if err != nil {
			return nil, false, err
		}
		items, isSlice := deltaAsSlice(delta)
		if isSlice {
			for _, item := range items {
				curSlice = append(curSlice, DeepClone(item))
			}
		} else {
			curSlice = append(curSlice, DeepClone(delta))
		}
		return curSlice, true, nil

	case ReducerSetUnion:
		curSlice, err := existingSlice(key, cur)
		if err != nil {
			return nil, false, err
		}
		items, isSlice := deltaAsSlice(delta)
		if !isSlice {
			items = []any{delta}
		}
		return canonicalSetUnion(curSlice, items), true, nil

	case ReducerMergeMap:
		curMap, err := existingMap(key, cur)
		if err != nil {
			return nil, false, err
		}
		deltaMap, ok := delta.(map[string]any)
		if !ok {
			return nil, false, fmt.Errorf("%w: key %q requires object delta for merge_map, got %T", ErrInvalidSchema, key, delta)
		}
		conflict := spec.Conflict
		if conflict == "" {
			conflict = ConflictError
		}

		deltaKeys := make([]string, 0, len(deltaMap))
		for dk := range deltaMap {
			deltaKeys = append(deltaKeys, dk)
		}
		slices.Sort(deltaKeys)

		for _, dk := range deltaKeys {
			dv := deltaMap[dk]
			if existing, exists := curMap[dk]; exists {
				if spec.ValueReducer != nil {
					merged, _, err := applyKey(key+"."+dk, *spec.ValueReducer, existing, dv, opts, prevVer)
					if err != nil {
						return nil, false, err
					}
					curMap[dk] = merged
					continue
				}
				if conflict == ConflictError {
					return nil, false, fmt.Errorf("%w: merge_map key conflict on %q.%q", ErrStateConflict, key, dk)
				}
			}
			curMap[dk] = DeepClone(dv)
		}
		return curMap, true, nil

	case ReducerCounterAdd:
		if err := checkNumericType(key, spec.Type, delta); err != nil {
			return nil, false, err
		}
		df, _ := toFloat64(delta)
		var cf float64
		if cur != nil {
			var ok bool
			cf, ok = toFloat64(cur)
			if !ok {
				return nil, false, fmt.Errorf("%w: current value for %q is not numeric (%T)", ErrInvalidSchema, key, cur)
			}
		}
		sum := cf + df
		if spec.Type == "integer" {
			return int64(math.Round(sum)), true, nil
		}
		return sum, true, nil

	case ReducerMax:
		if err := checkNumericType(key, spec.Type, delta); err != nil {
			return nil, false, err
		}
		df, _ := toFloat64(delta)
		if cur == nil {
			return normalizeNumericResult(spec.Type, df), true, nil
		}
		cf, ok := toFloat64(cur)
		if !ok {
			return nil, false, fmt.Errorf("%w: current value for %q is not numeric (%T)", ErrInvalidSchema, key, cur)
		}
		if df > cf {
			return normalizeNumericResult(spec.Type, df), true, nil
		}
		return normalizeNumericResult(spec.Type, cf), false, nil

	case ReducerMin:
		if err := checkNumericType(key, spec.Type, delta); err != nil {
			return nil, false, err
		}
		df, _ := toFloat64(delta)
		if cur == nil {
			return normalizeNumericResult(spec.Type, df), true, nil
		}
		cf, ok := toFloat64(cur)
		if !ok {
			return nil, false, fmt.Errorf("%w: current value for %q is not numeric (%T)", ErrInvalidSchema, key, cur)
		}
		if df < cf {
			return normalizeNumericResult(spec.Type, df), true, nil
		}
		return normalizeNumericResult(spec.Type, cf), false, nil

	default:
		return nil, false, fmt.Errorf("%w: unsupported reducer %q on key %q", ErrInvalidSchema, spec.Reducer, key)
	}
}

func compareVersion(a, b WriteVersion) int {
	if c := cmp.Compare(a.EventSeq, b.EventSeq); c != 0 {
		return c
	}
	return cmp.Compare(a.NodeID, b.NodeID)
}

func normalizeNumericResult(typ string, val float64) any {
	if typ == "integer" {
		return int64(math.Round(val))
	}
	return val
}

func checkNumericType(key, typ string, val any) error {
	f, ok := toFloat64(val)
	if !ok {
		return fmt.Errorf("%w: key %q requires numeric value, got %T", ErrInvalidSchema, key, val)
	}
	if typ == "integer" && math.Trunc(f) != f {
		return fmt.Errorf("%w: key %q requires integer value, got %v", ErrInvalidSchema, key, val)
	}
	return nil
}

func checkValueType(key, typ string, val any) error {
	if typ == "" || typ == "any" {
		return nil
	}
	switch typ {
	case "string":
		if _, ok := val.(string); !ok {
			return fmt.Errorf("%w: key %q expects string, got %T", ErrInvalidSchema, key, val)
		}
	case "boolean":
		if _, ok := val.(bool); !ok {
			return fmt.Errorf("%w: key %q expects boolean, got %T", ErrInvalidSchema, key, val)
		}
	case "integer":
		return checkNumericType(key, "integer", val)
	case "number":
		return checkNumericType(key, "number", val)
	case "array":
		if _, err := toAnySlice(val); err != nil {
			return fmt.Errorf("%w: key %q expects array, got %T", ErrInvalidSchema, key, val)
		}
	case "object":
		if _, ok := val.(map[string]any); !ok {
			return fmt.Errorf("%w: key %q expects object, got %T", ErrInvalidSchema, key, val)
		}
	default:
		return fmt.Errorf("%w: unsupported type %q", ErrInvalidSchema, typ)
	}
	return nil
}

func existingSlice(key string, cur any) ([]any, error) {
	if cur == nil {
		return []any{}, nil
	}
	arr, err := toAnySlice(cur)
	if err != nil {
		return nil, fmt.Errorf("%w: current value for %q is not an array (%T)", ErrInvalidSchema, key, cur)
	}
	out := make([]any, len(arr))
	for i, el := range arr {
		out[i] = DeepClone(el)
	}
	return out, nil
}

func existingMap(key string, cur any) (map[string]any, error) {
	if cur == nil {
		return map[string]any{}, nil
	}
	m, ok := cur.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("%w: current value for %q is not an object (%T)", ErrInvalidSchema, key, cur)
	}
	return cloneMap(m), nil
}

func deltaAsSlice(v any) ([]any, bool) {
	arr, err := toAnySlice(v)
	if err != nil {
		return nil, false
	}
	return arr, true
}

func toAnySlice(v any) ([]any, error) {
	if v == nil {
		return nil, errors.New("nil is not a slice")
	}
	if s, ok := v.([]any); ok {
		return s, nil
	}
	rv := reflect.ValueOf(v)
	if rv.Kind() != reflect.Slice {
		return nil, fmt.Errorf("not a slice: %T", v)
	}
	out := make([]any, rv.Len())
	for i := range rv.Len() {
		out[i] = rv.Index(i).Interface()
	}
	return out, nil
}

func toFloat64(v any) (float64, bool) {
	switch x := v.(type) {
	case int:
		return float64(x), true
	case int8:
		return float64(x), true
	case int16:
		return float64(x), true
	case int32:
		return float64(x), true
	case int64:
		return float64(x), true
	case uint:
		return float64(x), true
	case uint8:
		return float64(x), true
	case uint16:
		return float64(x), true
	case uint32:
		return float64(x), true
	case uint64:
		return float64(x), true
	case float32:
		f := float64(x)
		return f, !math.IsNaN(f) && !math.IsInf(f, 0)
	case float64:
		return x, !math.IsNaN(x) && !math.IsInf(x, 0)
	case json.Number:
		f, err := x.Float64()
		if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
			return 0, false
		}
		return f, true
	default:
		return 0, false
	}
}

func canonicalSetUnion(existing, added []any) []any {
	type tagged struct {
		val  any
		rank int
		num  float64
		key  string
	}

	makeTag := func(v any) tagged {
		cloned := DeepClone(v)
		switch x := cloned.(type) {
		case nil:
			return tagged{val: nil, rank: 0, key: "null"}
		case bool:
			if x {
				return tagged{val: true, rank: 1, key: "true"}
			}
			return tagged{val: false, rank: 1, key: "false"}
		case string:
			return tagged{val: x, rank: 3, key: x}
		default:
			if f, ok := toFloat64(x); ok {
				return tagged{val: f, rank: 2, num: f, key: fmt.Sprintf("%.17g", f)}
			}
			raw, _ := json.Marshal(cloned)
			return tagged{val: cloned, rank: 4, key: string(raw)}
		}
	}

	items := make([]tagged, 0, len(existing)+len(added))
	for _, el := range existing {
		items = append(items, makeTag(el))
	}
	for _, el := range added {
		items = append(items, makeTag(el))
	}

	slices.SortFunc(items, func(a, b tagged) int {
		if c := cmp.Compare(a.rank, b.rank); c != 0 {
			return c
		}
		if a.rank == 2 {
			return cmp.Compare(a.num, b.num)
		}
		return cmp.Compare(a.key, b.key)
	})

	out := make([]any, 0, len(items))
	for i, it := range items {
		if i > 0 && items[i-1].rank == it.rank && items[i-1].key == it.key && (it.rank != 2 || items[i-1].num == it.num) {
			continue
		}
		out = append(out, it.val)
	}
	return out
}

func cloneMap(m map[string]any) map[string]any {
	out := make(map[string]any, len(m))
	for k, v := range m {
		out[k] = DeepClone(v)
	}
	return out
}

// DeepClone returns a deep copy of JSON-compatible values.
func DeepClone(v any) any {
	if v == nil {
		return nil
	}
	switch x := v.(type) {
	case map[string]any:
		return cloneMap(x)
	case []any:
		out := make([]any, len(x))
		for i, el := range x {
			out[i] = DeepClone(el)
		}
		return out
	default:
		rv := reflect.ValueOf(v)
		if rv.Kind() == reflect.Slice {
			out := make([]any, rv.Len())
			for i := range rv.Len() {
				out[i] = DeepClone(rv.Index(i).Interface())
			}
			return out
		}
		return v
	}
}
