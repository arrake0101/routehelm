package flow

import (
	"fmt"
	"math"
	"strconv"
	"strings"
)

// WhenExpr is a compiled, side-effect-free boolean expression AST for step `when` guards.
type WhenExpr struct {
	raw  string
	root whenNode
}

// ParseWhen compiles a safe boolean expression without eval or shell execution.
// Supported syntax:
//   - Paths: steps.01-inspect.status, steps.01-inspect.data.bbrStatus, params.mode, host.role, host.tags
//   - Literals: 'text', "text", 123, 45.6, true, false, null
//   - Operators: ==, !=, <, <=, >, >=, contains, startswith, endswith, in
//   - Logic: &&, ||, !, (...)
func ParseWhen(expr string) (*WhenExpr, error) {
	trimmed := strings.TrimSpace(expr)
	if trimmed == "" {
		return nil, nil
	}
	if len(trimmed) > 2048 {
		return nil, fmt.Errorf("%w: expression exceeds 2048 bytes", ErrInvalidWhen)
	}
	var tokBuf [16]whenToken
	tokens, err := tokenizeWhenInto(trimmed, tokBuf[:0])
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidWhen, err)
	}
	p := whenParser{tokens: tokens}
	root, err := p.parseOr()
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidWhen, err)
	}
	if p.peek().kind != tokEOF {
		return nil, fmt.Errorf("%w: unexpected token %q at position %d", ErrInvalidWhen, p.peek().lit, p.peek().pos)
	}
	return &WhenExpr{raw: trimmed, root: root}, nil
}

// ValidateWhen verifies step `when` expression syntax without allocating an AST.
func ValidateWhen(expr string) error {
	trimmed := strings.TrimSpace(expr)
	if trimmed == "" {
		return nil
	}
	if len(trimmed) > 2048 {
		return fmt.Errorf("%w: expression exceeds 2048 bytes", ErrInvalidWhen)
	}
	var tokBuf [16]whenToken
	tokens, err := tokenizeWhenInto(trimmed, tokBuf[:0])
	if err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidWhen, err)
	}
	p := whenParser{tokens: tokens}
	if err := p.validateOr(); err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidWhen, err)
	}
	if p.peek().kind != tokEOF {
		return fmt.Errorf("%w: unexpected token %q at position %d", ErrInvalidWhen, p.peek().lit, p.peek().pos)
	}
	return nil
}

// Eval evaluates the compiled expression against scope (typically {"steps": ..., "params": ..., "host": ...}).
func (w *WhenExpr) Eval(scope map[string]any) (bool, error) {
	if w == nil || w.root == nil {
		return true, nil
	}
	v, err := w.root.eval(scope)
	if err != nil {
		return false, err
	}
	return isTruthy(v), nil
}

// EvalWhen parses and evaluates a when expression. Empty expression always evaluates to true.
func EvalWhen(expr string, scope map[string]any) (bool, error) {
	compiled, err := ParseWhen(expr)
	if err != nil {
		return false, err
	}
	return compiled.Eval(scope)
}

type tokKind int

const (
	tokEOF tokKind = iota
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
	tokAnd
	tokOr
	tokNot
	tokEq
	tokNeq
	tokLt
	tokLte
	tokGt
	tokGte
	tokContains
	tokStartsWith
	tokEndsWith
	tokIn
)

type whenToken struct {
	kind tokKind
	lit  string
	pos  int
}

func isWhenSpaceByte(c byte) bool {
	return c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\v' || c == '\f' || c == 0x85 || c == 0xA0
}

func tokenizeWhen(src string) ([]whenToken, error) {
	return tokenizeWhenInto(src, nil)
}

func tokenizeWhenInto(src string, out []whenToken) ([]whenToken, error) {
	i := 0
	n := len(src)
	for i < n {
		c := src[i]
		if isWhenSpaceByte(c) {
			i++
			continue
		}
		start := i
		switch {
		case c == '(':
			out = append(out, whenToken{kind: tokLParen, lit: "(", pos: start})
			i++
		case c == ')':
			out = append(out, whenToken{kind: tokRParen, lit: ")", pos: start})
			i++
		case c == '[':
			out = append(out, whenToken{kind: tokLBracket, lit: "[", pos: start})
			i++
		case c == ']':
			out = append(out, whenToken{kind: tokRBracket, lit: "]", pos: start})
			i++
		case c == ',':
			out = append(out, whenToken{kind: tokComma, lit: ",", pos: start})
			i++
		case c == '&' && i+1 < n && src[i+1] == '&':
			out = append(out, whenToken{kind: tokAnd, lit: "&&", pos: start})
			i += 2
		case c == '|' && i+1 < n && src[i+1] == '|':
			out = append(out, whenToken{kind: tokOr, lit: "||", pos: start})
			i += 2
		case c == '=' && i+1 < n && src[i+1] == '=':
			out = append(out, whenToken{kind: tokEq, lit: "==", pos: start})
			i += 2
		case c == '!' && i+1 < n && src[i+1] == '=':
			out = append(out, whenToken{kind: tokNeq, lit: "!=", pos: start})
			i += 2
		case c == '!':
			out = append(out, whenToken{kind: tokNot, lit: "!", pos: start})
			i++
		case c == '<' && i+1 < n && src[i+1] == '=':
			out = append(out, whenToken{kind: tokLte, lit: "<=", pos: start})
			i += 2
		case c == '<':
			out = append(out, whenToken{kind: tokLt, lit: "<", pos: start})
			i++
		case c == '>' && i+1 < n && src[i+1] == '=':
			out = append(out, whenToken{kind: tokGte, lit: ">=", pos: start})
			i += 2
		case c == '>':
			out = append(out, whenToken{kind: tokGt, lit: ">", pos: start})
			i++
		case c == '\'' || c == '"':
			quote := c
			i++
			litStart := i
			hasEscape := false
			closed := false
			for i < n {
				ch := src[i]
				if ch == '\\' && i+1 < n {
					hasEscape = true
					i += 2
					continue
				}
				if ch == quote {
					closed = true
					break
				}
				i++
			}
			if !closed {
				return nil, fmt.Errorf("unterminated string literal at position %d", start)
			}
			var lit string
			if !hasEscape {
				lit = src[litStart:i]
			} else {
				var sb strings.Builder
				sb.Grow(i - litStart)
				for j := litStart; j < i; j++ {
					ch := src[j]
					if ch == '\\' && j+1 < i {
						next := src[j+1]
						switch next {
						case 'n':
							sb.WriteByte('\n')
						case 't':
							sb.WriteByte('\t')
						default:
							sb.WriteByte(next)
						}
						j++
						continue
					}
					sb.WriteByte(ch)
				}
				lit = sb.String()
			}
			i++
			out = append(out, whenToken{kind: tokString, lit: lit, pos: start})
		case (c >= '0' && c <= '9') || (c == '-' && i+1 < n && src[i+1] >= '0' && src[i+1] <= '9'):
			i++
			seenDot := false
			for i < n {
				ch := src[i]
				if ch >= '0' && ch <= '9' {
					i++
				} else if ch == '.' && !seenDot {
					seenDot = true
					i++
				} else {
					break
				}
			}
			out = append(out, whenToken{kind: tokNumber, lit: src[start:i], pos: start})
		case isIdentStart(c):
			i++
			for i < n && isIdentPart(src[i]) {
				i++
			}
			word := src[start:i]
			switch len(word) {
			case 2:
				if equalFoldASCII(word, "or") {
					out = append(out, whenToken{kind: tokOr, lit: "||", pos: start})
					continue
				}
				if equalFoldASCII(word, "in") {
					out = append(out, whenToken{kind: tokIn, lit: "in", pos: start})
					continue
				}
			case 3:
				if equalFoldASCII(word, "and") {
					out = append(out, whenToken{kind: tokAnd, lit: "&&", pos: start})
					continue
				}
				if equalFoldASCII(word, "not") {
					out = append(out, whenToken{kind: tokNot, lit: "!", pos: start})
					continue
				}
				if equalFoldASCII(word, "nil") {
					out = append(out, whenToken{kind: tokNull, lit: "null", pos: start})
					continue
				}
			case 4:
				if equalFoldASCII(word, "true") {
					out = append(out, whenToken{kind: tokBool, lit: "true", pos: start})
					continue
				}
				if equalFoldASCII(word, "null") {
					out = append(out, whenToken{kind: tokNull, lit: "null", pos: start})
					continue
				}
			case 5:
				if equalFoldASCII(word, "false") {
					out = append(out, whenToken{kind: tokBool, lit: "false", pos: start})
					continue
				}
			case 8:
				if equalFoldASCII(word, "contains") {
					out = append(out, whenToken{kind: tokContains, lit: "contains", pos: start})
					continue
				}
				if equalFoldASCII(word, "endswith") {
					out = append(out, whenToken{kind: tokEndsWith, lit: "endswith", pos: start})
					continue
				}
			case 10:
				if equalFoldASCII(word, "startswith") {
					out = append(out, whenToken{kind: tokStartsWith, lit: "startswith", pos: start})
					continue
				}
			}
			out = append(out, whenToken{kind: tokIdent, lit: word, pos: start})
		default:
			return nil, fmt.Errorf("unexpected character %q at position %d", c, start)
		}
	}
	out = append(out, whenToken{kind: tokEOF, pos: n})
	return out, nil
}

func isIdentStart(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || c == '_'
}

func isIdentPart(c byte) bool {
	return isIdentStart(c) || (c >= '0' && c <= '9') || c == '.' || c == '-'
}

type whenNode interface {
	eval(scope map[string]any) (any, error)
}

type literalNode struct{ val any }

func (n literalNode) eval(_ map[string]any) (any, error) { return n.val, nil }

type listNode struct{ items []whenNode }

func (n listNode) eval(scope map[string]any) (any, error) {
	vals := make([]any, 0, len(n.items))
	for _, it := range n.items {
		v, err := it.eval(scope)
		if err != nil {
			return nil, err
		}
		vals = append(vals, v)
	}
	return vals, nil
}

type pathNode struct{ segments []string }

func (n pathNode) eval(scope map[string]any) (any, error) {
	return lookupPath(scope, n.segments), nil
}

type notNode struct{ inner whenNode }

func (n notNode) eval(scope map[string]any) (any, error) {
	v, err := n.inner.eval(scope)
	if err != nil {
		return nil, err
	}
	return !isTruthy(v), nil
}

type binaryNode struct {
	op    tokKind
	left  whenNode
	right whenNode
}

func (n binaryNode) eval(scope map[string]any) (any, error) {
	switch n.op {
	case tokAnd:
		lv, err := n.left.eval(scope)
		if err != nil {
			return nil, err
		}
		if !isTruthy(lv) {
			return false, nil
		}
		rv, err := n.right.eval(scope)
		if err != nil {
			return nil, err
		}
		return isTruthy(rv), nil
	case tokOr:
		lv, err := n.left.eval(scope)
		if err != nil {
			return nil, err
		}
		if isTruthy(lv) {
			return true, nil
		}
		rv, err := n.right.eval(scope)
		if err != nil {
			return nil, err
		}
		return isTruthy(rv), nil
	}

	lv, err := n.left.eval(scope)
	if err != nil {
		return nil, err
	}
	rv, err := n.right.eval(scope)
	if err != nil {
		return nil, err
	}

	switch n.op {
	case tokEq:
		return valuesEqual(lv, rv), nil
	case tokNeq:
		return !valuesEqual(lv, rv), nil
	case tokLt, tokLte, tokGt, tokGte:
		cmp, ok := compareValues(lv, rv)
		if !ok {
			return false, nil
		}
		switch n.op {
		case tokLt:
			return cmp < 0, nil
		case tokLte:
			return cmp <= 0, nil
		case tokGt:
			return cmp > 0, nil
		case tokGte:
			return cmp >= 0, nil
		}
	case tokContains:
		return valueContains(lv, rv), nil
	case tokStartsWith:
		return strings.HasPrefix(toStringValue(lv), toStringValue(rv)), nil
	case tokEndsWith:
		return strings.HasSuffix(toStringValue(lv), toStringValue(rv)), nil
	case tokIn:
		return valueContains(rv, lv), nil
	}
	return false, fmt.Errorf("unsupported operator %d", n.op)
}

const maxWhenNestingDepth = 64

type whenParser struct {
	tokens []whenToken
	idx    int
	depth  int
}

func (p *whenParser) enterDepth() error {
	p.depth++
	if p.depth > maxWhenNestingDepth {
		return fmt.Errorf("expression exceeds maximum nesting depth (%d)", maxWhenNestingDepth)
	}
	return nil
}

func (p *whenParser) leaveDepth() {
	if p.depth > 0 {
		p.depth--
	}
}

func (p *whenParser) peek() whenToken {
	if p.idx >= len(p.tokens) {
		return whenToken{kind: tokEOF}
	}
	return p.tokens[p.idx]
}

func (p *whenParser) next() whenToken {
	t := p.peek()
	if p.idx < len(p.tokens) {
		p.idx++
	}
	return t
}

func (p *whenParser) parseOr() (whenNode, error) {
	left, err := p.parseAnd()
	if err != nil {
		return nil, err
	}
	for p.peek().kind == tokOr {
		p.next()
		right, err := p.parseAnd()
		if err != nil {
			return nil, err
		}
		left = binaryNode{op: tokOr, left: left, right: right}
	}
	return left, nil
}

func (p *whenParser) parseAnd() (whenNode, error) {
	left, err := p.parseUnary()
	if err != nil {
		return nil, err
	}
	for p.peek().kind == tokAnd {
		p.next()
		right, err := p.parseUnary()
		if err != nil {
			return nil, err
		}
		left = binaryNode{op: tokAnd, left: left, right: right}
	}
	return left, nil
}

func (p *whenParser) parseUnary() (whenNode, error) {
	if p.peek().kind == tokNot {
		if err := p.enterDepth(); err != nil {
			return nil, err
		}
		defer p.leaveDepth()
		p.next()
		inner, err := p.parseUnary()
		if err != nil {
			return nil, err
		}
		return notNode{inner: inner}, nil
	}
	return p.parseComparison()
}

func (p *whenParser) parseComparison() (whenNode, error) {
	left, err := p.parsePrimary()
	if err != nil {
		return nil, err
	}
	switch p.peek().kind {
	case tokEq, tokNeq, tokLt, tokLte, tokGt, tokGte, tokContains, tokStartsWith, tokEndsWith, tokIn:
		op := p.next().kind
		right, err := p.parsePrimary()
		if err != nil {
			return nil, err
		}
		return binaryNode{op: op, left: left, right: right}, nil
	}
	return left, nil
}

func (p *whenParser) parsePrimary() (whenNode, error) {
	tok := p.peek()
	switch tok.kind {
	case tokLParen:
		if err := p.enterDepth(); err != nil {
			return nil, err
		}
		defer p.leaveDepth()
		p.next()
		node, err := p.parseOr()
		if err != nil {
			return nil, err
		}
		if p.peek().kind != tokRParen {
			return nil, fmt.Errorf("expected ')' at position %d", p.peek().pos)
		}
		p.next()
		return node, nil
	case tokLBracket:
		if err := p.enterDepth(); err != nil {
			return nil, err
		}
		defer p.leaveDepth()
		p.next()
		var items []whenNode
		if p.peek().kind != tokRBracket {
			for {
				item, err := p.parsePrimary()
				if err != nil {
					return nil, err
				}
				items = append(items, item)
				if p.peek().kind != tokComma {
					break
				}
				p.next()
			}
		}
		if p.peek().kind != tokRBracket {
			return nil, fmt.Errorf("expected ']' at position %d", p.peek().pos)
		}
		p.next()
		return listNode{items: items}, nil
	case tokString:
		p.next()
		return literalNode{val: tok.lit}, nil
	case tokNumber:
		p.next()
		f, err := strconv.ParseFloat(tok.lit, 64)
		if err != nil {
			return nil, fmt.Errorf("invalid number %q", tok.lit)
		}
		return literalNode{val: f}, nil
	case tokBool:
		p.next()
		return literalNode{val: tok.lit == "true"}, nil
	case tokNull:
		p.next()
		return literalNode{val: nil}, nil
	case tokIdent:
		p.next()
		segs := strings.Split(tok.lit, ".")
		for _, s := range segs {
			if s == "" {
				return nil, fmt.Errorf("invalid path %q", tok.lit)
			}
		}
		return pathNode{segments: segs}, nil
	default:
		return nil, fmt.Errorf("unexpected token %q at position %d", tok.lit, tok.pos)
	}
}

func (p *whenParser) validateOr() error {
	if err := p.validateAnd(); err != nil {
		return err
	}
	for p.peek().kind == tokOr {
		p.next()
		if err := p.validateAnd(); err != nil {
			return err
		}
	}
	return nil
}

func (p *whenParser) validateAnd() error {
	if err := p.validateUnary(); err != nil {
		return err
	}
	for p.peek().kind == tokAnd {
		p.next()
		if err := p.validateUnary(); err != nil {
			return err
		}
	}
	return nil
}

func (p *whenParser) validateUnary() error {
	if p.peek().kind == tokNot {
		if err := p.enterDepth(); err != nil {
			return err
		}
		p.next()
		err := p.validateUnary()
		p.leaveDepth()
		return err
	}
	return p.validateComparison()
}

func (p *whenParser) validateComparison() error {
	if err := p.validatePrimary(); err != nil {
		return err
	}
	switch p.peek().kind {
	case tokEq, tokNeq, tokLt, tokLte, tokGt, tokGte, tokContains, tokStartsWith, tokEndsWith, tokIn:
		p.next()
		return p.validatePrimary()
	}
	return nil
}

func (p *whenParser) validatePrimary() error {
	tok := p.peek()
	switch tok.kind {
	case tokLParen:
		if err := p.enterDepth(); err != nil {
			return err
		}
		p.next()
		if err := p.validateOr(); err != nil {
			p.leaveDepth()
			return err
		}
		if p.peek().kind != tokRParen {
			p.leaveDepth()
			return fmt.Errorf("expected ')' at position %d", p.peek().pos)
		}
		p.next()
		p.leaveDepth()
		return nil
	case tokLBracket:
		if err := p.enterDepth(); err != nil {
			return err
		}
		p.next()
		if p.peek().kind != tokRBracket {
			for {
				if err := p.validatePrimary(); err != nil {
					p.leaveDepth()
					return err
				}
				if p.peek().kind != tokComma {
					break
				}
				p.next()
			}
		}
		if p.peek().kind != tokRBracket {
			p.leaveDepth()
			return fmt.Errorf("expected ']' at position %d", p.peek().pos)
		}
		p.next()
		p.leaveDepth()
		return nil
	case tokString, tokBool, tokNull:
		p.next()
		return nil
	case tokNumber:
		p.next()
		if _, err := strconv.ParseFloat(tok.lit, 64); err != nil {
			return fmt.Errorf("invalid number %q", tok.lit)
		}
		return nil
	case tokIdent:
		p.next()
		lit := tok.lit
		if len(lit) == 0 || lit[0] == '.' || lit[len(lit)-1] == '.' || strings.Contains(lit, "..") {
			return fmt.Errorf("invalid path %q", lit)
		}
		return nil
	default:
		return fmt.Errorf("unexpected token %q at position %d", tok.lit, tok.pos)
	}
}

func lookupPath(scope map[string]any, segments []string) any {
	var cur any = scope
	for _, seg := range segments {
		if cur == nil {
			return nil
		}
		switch m := cur.(type) {
		case map[string]any:
			v, ok := m[seg]
			if !ok {
				return nil
			}
			cur = v
		case map[string]string:
			v, ok := m[seg]
			if !ok {
				return nil
			}
			cur = v
		default:
			return nil
		}
	}
	return cur
}

func isTruthy(v any) bool {
	if v == nil {
		return false
	}
	switch t := v.(type) {
	case bool:
		return t
	case string:
		return strings.TrimSpace(t) != ""
	case int:
		return t != 0
	case int64:
		return t != 0
	case float64:
		return t != 0 && !math.IsNaN(t)
	case []string:
		return len(t) > 0
	case []any:
		return len(t) > 0
	case map[string]any:
		return len(t) > 0
	default:
		return true
	}
}

func toFloatValue(v any) (float64, bool) {
	switch t := v.(type) {
	case int:
		return float64(t), true
	case int64:
		return float64(t), true
	case float64:
		return t, true
	case float32:
		return float64(t), true
	case string:
		f, err := strconv.ParseFloat(strings.TrimSpace(t), 64)
		return f, err == nil
	default:
		return 0, false
	}
}

func toStringValue(v any) string {
	if v == nil {
		return ""
	}
	switch t := v.(type) {
	case string:
		return t
	case bool:
		if t {
			return "true"
		}
		return "false"
	case int:
		return strconv.Itoa(t)
	case int64:
		return strconv.FormatInt(t, 10)
	case float64:
		return strconv.FormatFloat(t, 'f', -1, 64)
	default:
		return fmt.Sprintf("%v", v)
	}
}

func valuesEqual(a, b any) bool {
	if a == nil && b == nil {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	if ab, ok := a.(bool); ok {
		if bb, ok2 := b.(bool); ok2 {
			return ab == bb
		}
	}
	if af, ok := toFloatValue(a); ok {
		if bf, ok2 := toFloatValue(b); ok2 {
			return af == bf
		}
	}
	return toStringValue(a) == toStringValue(b)
}

func compareValues(a, b any) (int, bool) {
	if af, ok := toFloatValue(a); ok {
		if bf, ok2 := toFloatValue(b); ok2 {
			switch {
			case af < bf:
				return -1, true
			case af > bf:
				return 1, true
			default:
				return 0, true
			}
		}
	}
	if a == nil || b == nil {
		return 0, false
	}
	sa, sb := toStringValue(a), toStringValue(b)
	switch {
	case sa < sb:
		return -1, true
	case sa > sb:
		return 1, true
	default:
		return 0, true
	}
}

func valueContains(haystack, needle any) bool {
	if haystack == nil {
		return false
	}
	switch h := haystack.(type) {
	case string:
		return strings.Contains(h, toStringValue(needle))
	case []string:
		ns := toStringValue(needle)
		for _, item := range h {
			if item == ns {
				return true
			}
		}
		return false
	case []any:
		for _, item := range h {
			if valuesEqual(item, needle) {
				return true
			}
		}
		return false
	case map[string]any:
		_, ok := h[toStringValue(needle)]
		return ok
	case map[string]string:
		_, ok := h[toStringValue(needle)]
		return ok
	default:
		return strings.Contains(toStringValue(haystack), toStringValue(needle))
	}
}
