package expr

import (
	"errors"
	"strings"
	"testing"
)

func TestEvalBoolTable(t *testing.T) {
	ctx := map[string]any{
		"state": map[string]any{
			"diff_count": 3,
			"score":      0.75,
			"phase":      "verify",
			"active":     true,
			"tags":       []any{"alpha", "beta", "gamma"},
			"meta": map[string]any{
				"owner": "room_b",
				"empty": nil,
			},
		},
		"node": map[string]any{
			"id":      "mod_a.verify",
			"attempt": 2,
		},
		"result": map[string]any{
			"failure_class": "diff_mismatch",
			"summary":       "CRC32 mismatch on vector #17",
		},
		"edge": map[string]any{
			"traversal_count":  2,
			"max_traversals":   3,
			"budget_exhausted": false,
		},
	}

	tests := []struct {
		name string
		src  string
		want bool
	}{
		{"eq int", `state.diff_count == 3`, true},
		{"neq int", `state.diff_count != 0`, true},
		{"lt float", `state.score < 1.0`, true},
		{"lte int", `node.attempt <= 2`, true},
		{"gt int", `edge.max_traversals > edge.traversal_count`, true},
		{"gte negative", `-5 >= -10`, true},
		{"logical and", `state.active && state.phase == "verify"`, true},
		{"logical or short circuit", `true || (1 < "bad")`, true},
		{"logical and short circuit", `false && (1 < "bad")`, false},
		{"logical not", `!edge.budget_exhausted`, true},
		{"string escape", `state.phase == 'verify' && contains(result.summary, "CRC32")`, true},
		{"in array", `result.failure_class in ["compile_error", "diff_mismatch"]`, true},
		{"not in array", `!("timeout" in ["compile_error", "diff_mismatch"])`, true},
		{"in map keys", `"owner" in state.meta`, true},
		{"in string", `"vector" in result.summary`, true},
		{"contains array", `contains(state.tags, "beta")`, true},
		{"contains map", `contains(state.meta, "owner")`, true},
		{"len array", `len(state.tags) == 3`, true},
		{"len string", `len(state.phase) == 6`, true},
		{"len map", `len(state.meta) == 2`, true},
		{"len missing null", `len(state.missing) == 0`, true},
		{"missing nested path is null", `state.meta.nonexistent == null`, true},
		{"explicit null", `state.meta.empty == null`, true},
		{"parenthesized precedence", `(state.diff_count > 0 && !edge.budget_exhausted) || state.phase == "done"`, true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := EvalBool(tc.src, ctx)
			if err != nil {
				t.Fatalf("EvalBool(%q) unexpected error: %v", tc.src, err)
			}
			if got != tc.want {
				t.Fatalf("EvalBool(%q) = %v, want %v", tc.src, got, tc.want)
			}
		})
	}
}

func TestParseErrors(t *testing.T) {
	badExprs := []struct {
		name string
		src  string
	}{
		{"empty", "   "},
		{"single equals", "state.x = 1"},
		{"single amp", "true & false"},
		{"single pipe", "true | false"},
		{"unknown root", "env.SECRET == 'abc'"},
		{"unknown function", "exec('rm -rf /')"},
		{"wrong arity len", "len(state.a, state.b)"},
		{"wrong arity contains", "contains(state.a)"},
		{"unterminated string", `state.a == "abc`},
		{"trailing tokens", `true false`},
		{"bad escape", `state.a == "\q"`},
		{"exceeds max AST depth", strings.Repeat("(", MaxASTDepth+2) + "true" + strings.Repeat(")", MaxASTDepth+2)},
		{"deep unary exceeds depth", strings.Repeat("!", MaxASTDepth+2) + "true"},
	}

	for _, tc := range badExprs {
		t.Run(tc.name, func(t *testing.T) {
			err := Validate(tc.src)
			if !errors.Is(err, ErrInvalidCondition) {
				t.Fatalf("Validate(%q) error = %v, want ErrInvalidCondition", tc.src, err)
			}
		})
	}
}

func TestEvalOpLimitAndTypeErrors(t *testing.T) {
	big := make([]any, MaxEvalOps+20)
	for i := range big {
		big[i] = i
	}
	ctx := map[string]any{
		"state": map[string]any{
			"items": big,
			"name":  "organon",
		},
	}

	if _, err := EvalBool(`999999 in state.items`, ctx); !errors.Is(err, ErrInvalidCondition) {
		t.Fatalf("expected ErrInvalidCondition on op-limit exceeded, got %v", err)
	}

	if _, err := EvalBool(`state.name`, ctx); !errors.Is(err, ErrInvalidCondition) {
		t.Fatalf("expected ErrInvalidCondition on non-bool expression, got %v", err)
	}

	if _, err := EvalBool(`state.name < 10`, ctx); !errors.Is(err, ErrInvalidCondition) {
		t.Fatalf("expected ErrInvalidCondition on string < number, got %v", err)
	}
}
