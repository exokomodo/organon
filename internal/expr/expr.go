// Package expr implements Organon's safe, bounded condition expression DSL.
package expr

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"reflect"
	"strconv"
	"strings"
	"unicode"
)

const (
	// MaxASTDepth is the maximum permitted syntax tree depth.
	MaxASTDepth = 16
	// MaxEvalOps is the maximum permitted evaluation steps per expression evaluation.
	MaxEvalOps = 256
)

// ErrInvalidCondition indicates a syntax, semantic, depth, or evaluation-limit violation.
var ErrInvalidCondition = errors.New("invalid condition expression")

var allowedRoots = map[string]struct{}{
	"state":  {},
	"node":   {},
	"result": {},
	"edge":   {},
}

type tokenKind int

const (
	tokEOF tokenKind = iota
	tokIdent
	tokString
	tokNumber
	tokBool
	tokNull
	tokLParen
	tokRParen
	tokLBracket
	tokRBracket
	tokComma
	tokDot
	tokBang
	tokMinus
	tokEq
	tokNeq
	tokLt
	tokLte
	tokGt
	tokGte
	tokAnd
	tokOr
	tokIn
)

type token struct {
	kind tokenKind
	raw  string
	pos  int
}

func tokenize(src string) ([]token, error) {
	var tokens []token
	i := 0
	n := len(src)

	for i < n {
		ch := src[i]
		if unicode.IsSpace(rune(ch)) {
			i++
			continue
		}

		switch ch {
		case '(':
			tokens = append(tokens, token{kind: tokLParen, raw: "(", pos: i})
			i++
		case ')':
			tokens = append(tokens, token{kind: tokRParen, raw: ")", pos: i})
			i++
		case '[':
			tokens = append(tokens, token{kind: tokLBracket, raw: "[", pos: i})
			i++
		case ']':
			tokens = append(tokens, token{kind: tokRBracket, raw: "]", pos: i})
			i++
		case ',':
			tokens = append(tokens, token{kind: tokComma, raw: ",", pos: i})
			i++
		case '.':
			tokens = append(tokens, token{kind: tokDot, raw: ".", pos: i})
			i++
		case '-':
			tokens = append(tokens, token{kind: tokMinus, raw: "-", pos: i})
			i++
		case '!':
			if i+1 < n && src[i+1] == '=' {
				tokens = append(tokens, token{kind: tokNeq, raw: "!=", pos: i})
				i += 2
			} else {
				tokens = append(tokens, token{kind: tokBang, raw: "!", pos: i})
				i++
			}
		case '=':
			if i+1 < n && src[i+1] == '=' {
				tokens = append(tokens, token{kind: tokEq, raw: "==", pos: i})
				i += 2
			} else {
				return nil, fmt.Errorf("%w: unexpected '=' at position %d (use '==')", ErrInvalidCondition, i)
			}
		case '<':
			if i+1 < n && src[i+1] == '=' {
				tokens = append(tokens, token{kind: tokLte, raw: "<=", pos: i})
				i += 2
			} else {
				tokens = append(tokens, token{kind: tokLt, raw: "<", pos: i})
				i++
			}
		case '>':
			if i+1 < n && src[i+1] == '=' {
				tokens = append(tokens, token{kind: tokGte, raw: ">=", pos: i})
				i += 2
			} else {
				tokens = append(tokens, token{kind: tokGt, raw: ">", pos: i})
				i++
			}
		case '&':
			if i+1 < n && src[i+1] == '&' {
				tokens = append(tokens, token{kind: tokAnd, raw: "&&", pos: i})
				i += 2
			} else {
				return nil, fmt.Errorf("%w: unexpected '&' at position %d (use '&&')", ErrInvalidCondition, i)
			}
		case '|':
			if i+1 < n && src[i+1] == '|' {
				tokens = append(tokens, token{kind: tokOr, raw: "||", pos: i})
				i += 2
			} else {
				return nil, fmt.Errorf("%w: unexpected '|' at position %d (use '||')", ErrInvalidCondition, i)
			}
		case '"', '\'':
			s, next, err := scanString(src, i)
			if err != nil {
				return nil, err
			}
			tokens = append(tokens, token{kind: tokString, raw: s, pos: i})
			i = next
		default:
			switch {
			case isDigit(ch):
				num, next, err := scanNumber(src, i)
				if err != nil {
					return nil, err
				}
				tokens = append(tokens, token{kind: tokNumber, raw: num, pos: i})
				i = next
			case isIdentStart(ch):
				start := i
				for i < n && isIdentPart(src[i]) {
					i++
				}
				word := src[start:i]
				switch word {
				case "true", "false":
					tokens = append(tokens, token{kind: tokBool, raw: word, pos: start})
				case "null":
					tokens = append(tokens, token{kind: tokNull, raw: word, pos: start})
				case "in":
					tokens = append(tokens, token{kind: tokIn, raw: word, pos: start})
				default:
					tokens = append(tokens, token{kind: tokIdent, raw: word, pos: start})
				}
			default:
				return nil, fmt.Errorf("%w: unexpected character %q at position %d", ErrInvalidCondition, ch, i)
			}
		}
	}

	tokens = append(tokens, token{kind: tokEOF, pos: n})
	return tokens, nil
}

func scanString(src string, start int) (string, int, error) {
	quote := src[start]
	var b strings.Builder
	i := start + 1
	for i < len(src) {
		ch := src[i]
		if ch == quote {
			return b.String(), i + 1, nil
		}
		if ch == '\\' {
			i++
			if i >= len(src) {
				return "", 0, fmt.Errorf("%w: unterminated escape sequence at position %d", ErrInvalidCondition, start)
			}
			switch src[i] {
			case '\\', '"', '\'':
				b.WriteByte(src[i])
			case 'n':
				b.WriteByte('\n')
			case 'r':
				b.WriteByte('\r')
			case 't':
				b.WriteByte('\t')
			default:
				return "", 0, fmt.Errorf("%w: unknown escape \\%c at position %d", ErrInvalidCondition, src[i], i)
			}
			i++
			continue
		}
		b.WriteByte(ch)
		i++
	}
	return "", 0, fmt.Errorf("%w: unterminated string literal at position %d", ErrInvalidCondition, start)
}

func scanNumber(src string, start int) (string, int, error) {
	i := start
	n := len(src)
	hasDot := false
	for i < n {
		ch := src[i]
		if isDigit(ch) {
			i++
			continue
		}
		if ch == '.' && !hasDot && i+1 < n && isDigit(src[i+1]) {
			hasDot = true
			i++
			continue
		}
		break
	}
	if i < n && (src[i] == 'e' || src[i] == 'E') {
		i++
		if i < n && (src[i] == '+' || src[i] == '-') {
			i++
		}
		expStart := i
		for i < n && isDigit(src[i]) {
			i++
		}
		if i == expStart {
			return "", 0, fmt.Errorf("%w: invalid number exponent at position %d", ErrInvalidCondition, start)
		}
	}
	return src[start:i], i, nil
}

func isDigit(b byte) bool {
	return b >= '0' && b <= '9'
}

func isIdentStart(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || b == '_'
}

func isIdentPart(b byte) bool {
	return isIdentStart(b) || isDigit(b)
}

// Program is a compiled, validated condition expression.
type Program struct {
	source string
	root   node
}

// Source returns the original condition expression string.
func (p *Program) Source() string {
	return p.source
}

// Parse compiles and validates a condition expression string.
func Parse(src string) (*Program, error) {
	trimmed := strings.TrimSpace(src)
	if trimmed == "" {
		return nil, fmt.Errorf("%w: empty expression", ErrInvalidCondition)
	}
	tokens, err := tokenize(trimmed)
	if err != nil {
		return nil, err
	}
	p := &parser{tokens: tokens}
	root, err := p.parseOr(1)
	if err != nil {
		return nil, err
	}
	if p.peek().kind != tokEOF {
		return nil, fmt.Errorf("%w: unexpected token %q at position %d", ErrInvalidCondition, p.peek().raw, p.peek().pos)
	}
	return &Program{source: trimmed, root: root}, nil
}

// Validate checks whether src is a syntactically valid, depth-bounded condition expression.
func Validate(src string) error {
	_, err := Parse(src)
	return err
}

// EvalBool compiles and evaluates src as a boolean against ctx.
func EvalBool(src string, ctx map[string]any) (bool, error) {
	prog, err := Parse(src)
	if err != nil {
		return false, err
	}
	return prog.EvalBool(ctx)
}

// Eval evaluates the compiled expression against ctx, enforcing MaxEvalOps.
func (p *Program) Eval(ctx map[string]any) (any, error) {
	ev := &evaluator{ctx: ctx}
	return ev.eval(p.root)
}

// EvalBool evaluates the compiled expression against ctx and requires a boolean result.
func (p *Program) EvalBool(ctx map[string]any) (bool, error) {
	v, err := p.Eval(ctx)
	if err != nil {
		return false, err
	}
	b, ok := v.(bool)
	if !ok {
		return false, fmt.Errorf("%w: expression evaluated to %T, want bool", ErrInvalidCondition, v)
	}
	return b, nil
}

type node interface {
	nodeMarker()
}

type literalNode struct {
	value any
}

func (*literalNode) nodeMarker() {}

type arrayNode struct {
	elements []node
}

func (*arrayNode) nodeMarker() {}

type pathNode struct {
	segments []string
}

func (*pathNode) nodeMarker() {}

type unaryNode struct {
	op   tokenKind
	expr node
}

func (*unaryNode) nodeMarker() {}

type binaryNode struct {
	op    tokenKind
	left  node
	right node
}

func (*binaryNode) nodeMarker() {}

type callNode struct {
	name string
	args []node
}

func (*callNode) nodeMarker() {}

type parser struct {
	tokens []token
	pos    int
}

func (p *parser) peek() token {
	return p.tokens[p.pos]
}

func (p *parser) next() token {
	tok := p.tokens[p.pos]
	if p.pos < len(p.tokens)-1 {
		p.pos++
	}
	return tok
}

func checkDepth(depth int) error {
	if depth > MaxASTDepth {
		return fmt.Errorf("%w: expression exceeds max AST depth of %d", ErrInvalidCondition, MaxASTDepth)
	}
	return nil
}

func (p *parser) parseOr(depth int) (node, error) {
	if err := checkDepth(depth); err != nil {
		return nil, err
	}
	left, err := p.parseAnd(depth)
	if err != nil {
		return nil, err
	}
	curDepth := depth
	for p.peek().kind == tokOr {
		op := p.next().kind
		curDepth++
		if err := checkDepth(curDepth); err != nil {
			return nil, err
		}
		right, err := p.parseAnd(curDepth)
		if err != nil {
			return nil, err
		}
		left = &binaryNode{op: op, left: left, right: right}
	}
	return left, nil
}

func (p *parser) parseAnd(depth int) (node, error) {
	if err := checkDepth(depth); err != nil {
		return nil, err
	}
	left, err := p.parseComparison(depth)
	if err != nil {
		return nil, err
	}
	curDepth := depth
	for p.peek().kind == tokAnd {
		op := p.next().kind
		curDepth++
		if err := checkDepth(curDepth); err != nil {
			return nil, err
		}
		right, err := p.parseComparison(curDepth)
		if err != nil {
			return nil, err
		}
		left = &binaryNode{op: op, left: left, right: right}
	}
	return left, nil
}

func (p *parser) parseComparison(depth int) (node, error) {
	if err := checkDepth(depth); err != nil {
		return nil, err
	}
	left, err := p.parseUnary(depth)
	if err != nil {
		return nil, err
	}
	switch p.peek().kind {
	case tokEq, tokNeq, tokLt, tokLte, tokGt, tokGte, tokIn:
		op := p.next().kind
		if err := checkDepth(depth + 1); err != nil {
			return nil, err
		}
		right, err := p.parseUnary(depth + 1)
		if err != nil {
			return nil, err
		}
		return &binaryNode{op: op, left: left, right: right}, nil
	default:
		return left, nil
	}
}

func (p *parser) parseUnary(depth int) (node, error) {
	if err := checkDepth(depth); err != nil {
		return nil, err
	}
	switch p.peek().kind {
	case tokBang, tokMinus:
		op := p.next().kind
		sub, err := p.parseUnary(depth + 1)
		if err != nil {
			return nil, err
		}
		return &unaryNode{op: op, expr: sub}, nil
	default:
		return p.parsePrimary(depth)
	}
}

func (p *parser) parsePrimary(depth int) (node, error) {
	if err := checkDepth(depth); err != nil {
		return nil, err
	}
	tok := p.peek()
	switch tok.kind {
	case tokString:
		p.next()
		return &literalNode{value: tok.raw}, nil
	case tokNumber:
		p.next()
		f, err := strconv.ParseFloat(tok.raw, 64)
		if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
			return nil, fmt.Errorf("%w: invalid number %q at position %d", ErrInvalidCondition, tok.raw, tok.pos)
		}
		return &literalNode{value: f}, nil
	case tokBool:
		p.next()
		return &literalNode{value: tok.raw == "true"}, nil
	case tokNull:
		p.next()
		return &literalNode{value: nil}, nil
	case tokLParen:
		p.next()
		inner, err := p.parseOr(depth + 1)
		if err != nil {
			return nil, err
		}
		if p.peek().kind != tokRParen {
			return nil, fmt.Errorf("%w: expected ')' at position %d", ErrInvalidCondition, p.peek().pos)
		}
		p.next()
		return inner, nil
	case tokLBracket:
		p.next()
		var elems []node
		if p.peek().kind != tokRBracket {
			for {
				el, err := p.parseOr(depth + 1)
				if err != nil {
					return nil, err
				}
				elems = append(elems, el)
				if p.peek().kind != tokComma {
					break
				}
				p.next()
			}
		}
		if p.peek().kind != tokRBracket {
			return nil, fmt.Errorf("%w: expected ']' at position %d", ErrInvalidCondition, p.peek().pos)
		}
		p.next()
		return &arrayNode{elements: elems}, nil
	case tokIdent:
		p.next()
		if p.peek().kind == tokLParen {
			return p.parseCall(tok, depth+1)
		}
		return p.parsePath(tok)
	default:
		return nil, fmt.Errorf("%w: unexpected token %q at position %d", ErrInvalidCondition, tok.raw, tok.pos)
	}
}

func (p *parser) parseCall(nameTok token, depth int) (node, error) {
	if err := checkDepth(depth); err != nil {
		return nil, err
	}
	var wantArgs int
	switch nameTok.raw {
	case "contains":
		wantArgs = 2
	case "len":
		wantArgs = 1
	default:
		return nil, fmt.Errorf("%w: unknown function %q at position %d", ErrInvalidCondition, nameTok.raw, nameTok.pos)
	}

	p.next() // consume '('
	var args []node
	if p.peek().kind != tokRParen {
		for {
			arg, err := p.parseOr(depth)
			if err != nil {
				return nil, err
			}
			args = append(args, arg)
			if p.peek().kind != tokComma {
				break
			}
			p.next()
		}
	}
	if p.peek().kind != tokRParen {
		return nil, fmt.Errorf("%w: expected ')' after arguments to %q at position %d", ErrInvalidCondition, nameTok.raw, p.peek().pos)
	}
	p.next()

	if len(args) != wantArgs {
		return nil, fmt.Errorf("%w: function %q expects %d argument(s), got %d", ErrInvalidCondition, nameTok.raw, wantArgs, len(args))
	}
	return &callNode{name: nameTok.raw, args: args}, nil
}

func (p *parser) parsePath(rootTok token) (node, error) {
	if _, ok := allowedRoots[rootTok.raw]; !ok {
		return nil, fmt.Errorf("%w: unknown root identifier %q (allowed: state, node, result, edge)", ErrInvalidCondition, rootTok.raw)
	}
	segments := []string{rootTok.raw}
	for p.peek().kind == tokDot {
		p.next()
		seg := p.peek()
		if seg.kind != tokIdent && seg.kind != tokIn && seg.kind != tokBool && seg.kind != tokNull {
			return nil, fmt.Errorf("%w: expected field name after '.' at position %d", ErrInvalidCondition, seg.pos)
		}
		p.next()
		segments = append(segments, seg.raw)
	}
	return &pathNode{segments: segments}, nil
}

type evaluator struct {
	ctx map[string]any
	ops int
}

func (e *evaluator) step() error {
	e.ops++
	if e.ops > MaxEvalOps {
		return fmt.Errorf("%w: evaluation exceeded max op limit of %d", ErrInvalidCondition, MaxEvalOps)
	}
	return nil
}

func (e *evaluator) eval(n node) (any, error) {
	if err := e.step(); err != nil {
		return nil, err
	}

	switch x := n.(type) {
	case *literalNode:
		return x.value, nil
	case *arrayNode:
		out := make([]any, 0, len(x.elements))
		for _, el := range x.elements {
			v, err := e.eval(el)
			if err != nil {
				return nil, err
			}
			out = append(out, v)
		}
		return out, nil
	case *pathNode:
		return e.evalPath(x.segments)
	case *unaryNode:
		v, err := e.eval(x.expr)
		if err != nil {
			return nil, err
		}
		switch x.op {
		case tokBang:
			b, ok := v.(bool)
			if !ok {
				return nil, fmt.Errorf("%w: operator '!' requires bool operand, got %T", ErrInvalidCondition, v)
			}
			return !b, nil
		case tokMinus:
			f, ok := toNumber(v)
			if !ok {
				return nil, fmt.Errorf("%w: unary '-' requires numeric operand, got %T", ErrInvalidCondition, v)
			}
			return -f, nil
		default:
			return nil, fmt.Errorf("%w: unsupported unary operator", ErrInvalidCondition)
		}
	case *binaryNode:
		return e.evalBinary(x)
	case *callNode:
		return e.evalCall(x)
	default:
		return nil, fmt.Errorf("%w: unknown AST node", ErrInvalidCondition)
	}
}

func (e *evaluator) evalPath(segments []string) (any, error) {
	var cur any = e.ctx
	for _, seg := range segments {
		if err := e.step(); err != nil {
			return nil, err
		}
		if cur == nil {
			return nil, nil
		}
		m, ok := cur.(map[string]any)
		if !ok {
			return nil, nil
		}
		cur, ok = m[seg]
		if !ok {
			return nil, nil
		}
	}
	return normalizeValue(cur), nil
}

func (e *evaluator) evalBinary(b *binaryNode) (any, error) {
	if b.op == tokAnd || b.op == tokOr {
		lv, err := e.eval(b.left)
		if err != nil {
			return nil, err
		}
		lb, ok := lv.(bool)
		if !ok {
			return nil, fmt.Errorf("%w: logical operator requires bool left operand, got %T", ErrInvalidCondition, lv)
		}
		if b.op == tokAnd && !lb {
			return false, nil
		}
		if b.op == tokOr && lb {
			return true, nil
		}
		rv, err := e.eval(b.right)
		if err != nil {
			return nil, err
		}
		rb, ok := rv.(bool)
		if !ok {
			return nil, fmt.Errorf("%w: logical operator requires bool right operand, got %T", ErrInvalidCondition, rv)
		}
		return rb, nil
	}

	lv, err := e.eval(b.left)
	if err != nil {
		return nil, err
	}
	rv, err := e.eval(b.right)
	if err != nil {
		return nil, err
	}

	switch b.op {
	case tokEq:
		return valuesEqual(lv, rv), nil
	case tokNeq:
		return !valuesEqual(lv, rv), nil
	case tokLt, tokLte, tokGt, tokGte:
		return compareOrdered(b.op, lv, rv)
	case tokIn:
		return e.evalContains(rv, lv)
	default:
		return nil, fmt.Errorf("%w: unsupported binary operator", ErrInvalidCondition)
	}
}

func (e *evaluator) evalCall(c *callNode) (any, error) {
	switch c.name {
	case "len":
		v, err := e.eval(c.args[0])
		if err != nil {
			return nil, err
		}
		if v == nil {
			return float64(0), nil
		}
		switch x := v.(type) {
		case string:
			return float64(len(x)), nil
		case []any:
			return float64(len(x)), nil
		case map[string]any:
			return float64(len(x)), nil
		default:
			rv := reflect.ValueOf(v)
			if rv.Kind() == reflect.Slice || rv.Kind() == reflect.Map {
				return float64(rv.Len()), nil
			}
			return nil, fmt.Errorf("%w: len() unsupported for %T", ErrInvalidCondition, v)
		}
	case "contains":
		container, err := e.eval(c.args[0])
		if err != nil {
			return nil, err
		}
		needle, err := e.eval(c.args[1])
		if err != nil {
			return nil, err
		}
		return e.evalContains(container, needle)
	default:
		return nil, fmt.Errorf("%w: unknown function %q", ErrInvalidCondition, c.name)
	}
}

func (e *evaluator) evalContains(container, needle any) (bool, error) {
	if container == nil {
		return false, nil
	}
	switch c := container.(type) {
	case string:
		sub, ok := needle.(string)
		if !ok {
			return false, fmt.Errorf("%w: string membership requires string needle, got %T", ErrInvalidCondition, needle)
		}
		return strings.Contains(c, sub), nil
	case []any:
		for _, item := range c {
			if err := e.step(); err != nil {
				return false, err
			}
			if valuesEqual(item, needle) {
				return true, nil
			}
		}
		return false, nil
	case map[string]any:
		key, ok := needle.(string)
		if !ok {
			return false, nil
		}
		_, exists := c[key]
		return exists, nil
	default:
		rv := reflect.ValueOf(container)
		if rv.Kind() == reflect.Slice {
			for i := range rv.Len() {
				if err := e.step(); err != nil {
					return false, err
				}
				if valuesEqual(normalizeValue(rv.Index(i).Interface()), needle) {
					return true, nil
				}
			}
			return false, nil
		}
		return false, fmt.Errorf("%w: membership check unsupported for container %T", ErrInvalidCondition, container)
	}
}

func compareOrdered(op tokenKind, lv, rv any) (bool, error) {
	if lf, lok := toNumber(lv); lok {
		rf, rok := toNumber(rv)
		if !rok {
			return false, fmt.Errorf("%w: cannot compare number with %T", ErrInvalidCondition, rv)
		}
		switch op {
		case tokLt:
			return lf < rf, nil
		case tokLte:
			return lf <= rf, nil
		case tokGt:
			return lf > rf, nil
		case tokGte:
			return lf >= rf, nil
		}
	}
	if ls, lok := lv.(string); lok {
		rs, rok := rv.(string)
		if !rok {
			return false, fmt.Errorf("%w: cannot compare string with %T", ErrInvalidCondition, rv)
		}
		switch op {
		case tokLt:
			return ls < rs, nil
		case tokLte:
			return ls <= rs, nil
		case tokGt:
			return ls > rs, nil
		case tokGte:
			return ls >= rs, nil
		}
	}
	return false, fmt.Errorf("%w: ordered comparison unsupported for %T and %T", ErrInvalidCondition, lv, rv)
}

func toNumber(v any) (float64, bool) {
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
		return float64(x), true
	case float64:
		return x, true
	case json.Number:
		f, err := x.Float64()
		if err != nil {
			return 0, false
		}
		return f, true
	default:
		return 0, false
	}
}

func normalizeValue(v any) any {
	if v == nil {
		return nil
	}
	if f, ok := toNumber(v); ok {
		return f
	}
	return v
}

func valuesEqual(a, b any) bool {
	if a == nil && b == nil {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	if af, aok := toNumber(a); aok {
		bf, bok := toNumber(b)
		return bok && af == bf
	}
	return reflect.DeepEqual(normalizeDeep(a), normalizeDeep(b))
}

func normalizeDeep(v any) any {
	if v == nil {
		return nil
	}
	if f, ok := toNumber(v); ok {
		return f
	}
	switch x := v.(type) {
	case []any:
		out := make([]any, len(x))
		for i, el := range x {
			out[i] = normalizeDeep(el)
		}
		return out
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, val := range x {
			out[k] = normalizeDeep(val)
		}
		return out
	default:
		rv := reflect.ValueOf(v)
		if rv.Kind() == reflect.Slice {
			out := make([]any, rv.Len())
			for i := range rv.Len() {
				out[i] = normalizeDeep(rv.Index(i).Interface())
			}
			return out
		}
		return v
	}
}
