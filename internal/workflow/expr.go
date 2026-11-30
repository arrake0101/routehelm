package workflow

import (
	"fmt"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"unicode"
)

var reMustache = regexp.MustCompile(`\{\{([\s\S]*?)\}\}`)

var builtinExprRoots = map[string]bool{
	"inputs":  true,
	"item":    true,
	"config":  true,
	"vars":    true,
	"host":    true,
	"slot":    true,
	"trigger": true,
	"steps":   true,
	"画像":      true,
	"延迟":      true,
	"欺诈":      true,
	"解锁":      true,
	"路由":      true,
	"测速":      true,
	"日志":      true,
}

type tokenKind int

const (
	tokEOF tokenKind = iota
	tokIdent
	tokNumber
	tokString
	tokBool
	tokNull
	tokDot
	tokLParen
	tokRParen
	tokNot
	tokAnd
	tokOr
	tokEq
	tokNeq
	tokLt
	tokLte
	tokGt
	tokGte
	tokContains
	tokIn
	tokComma
	tokLBracket
	tokRBracket
	tokMinus
)

type exprToken struct {
	kind tokenKind
	val  string
}

func tokenizeExpr(src string) ([]exprToken, error) {
	var out []exprToken
	runes := []rune(src)
	i := 0
	for i < len(runes) {
		r := runes[i]
		if unicode.IsSpace(r) {
			i++
			continue
		}
		if i+1 < len(runes) {
			two := string(runes[i : i+2])
			switch two {
			case "&&":
				out = append(out, exprToken{kind: tokAnd, val: two})
				i += 2
				continue
			case "||":
				out = append(out, exprToken{kind: tokOr, val: two})
				i += 2
				continue
			case "==":
				out = append(out, exprToken{kind: tokEq, val: two})
				i += 2
				continue
			case "!=":
				out = append(out, exprToken{kind: tokNeq, val: two})
				i += 2
				continue
			case "<=":
				out = append(out, exprToken{kind: tokLte, val: two})
				i += 2
				continue
			case ">=":
				out = append(out, exprToken{kind: tokGte, val: two})
				i += 2
				continue
			}
		}
		switch r {
		case '.':
			out = append(out, exprToken{kind: tokDot, val: "."})
			i++
		case '(':
			out = append(out, exprToken{kind: tokLParen, val: "("})
			i++
		case ')':
			out = append(out, exprToken{kind: tokRParen, val: ")"})
			i++
		case '[':
			out = append(out, exprToken{kind: tokLBracket, val: "["})
			i++
		case ']':
			out = append(out, exprToken{kind: tokRBracket, val: "]"})
			i++
		case ',':
			out = append(out, exprToken{kind: tokComma, val: ","})
			i++
		case '!':
			out = append(out, exprToken{kind: tokNot, val: "!"})
			i++
		case '<':
			out = append(out, exprToken{kind: tokLt, val: "<"})
			i++
		case '>':
			out = append(out, exprToken{kind: tokGt, val: ">"})
			i++
		case '-':
			out = append(out, exprToken{kind: tokMinus, val: "-"})
			i++
		case '"', '\'':
			quote := r
			i++
			var sb strings.Builder
			closed := false
			for i < len(runes) {
				if runes[i] == '\\' && i+1 < len(runes) {
					sb.WriteRune(runes[i+1])
					i += 2
					continue
				}
				if runes[i] == quote {
					closed = true
					i++
					break
				}
				sb.WriteRune(runes[i])
				i++
			}
			if !closed {
				return nil, fmt.Errorf("%w: unterminated string literal", ErrExpressionInvalid)
			}
			out = append(out, exprToken{kind: tokString, val: sb.String()})
		default:
			if unicode.IsDigit(r) {
				start := i
				dotSeen := false
				for i < len(runes) && (unicode.IsDigit(runes[i]) || (runes[i] == '.' && !dotSeen)) {
					if runes[i] == '.' {
						dotSeen = true
					}
					i++
				}
				out = append(out, exprToken{kind: tokNumber, val: string(runes[start:i])})
			} else if isIdentStart(r) {
				start := i
				for i < len(runes) && isIdentPart(runes[i]) {
					i++
				}
				word := string(runes[start:i])
				switch word {
				case "true", "false":
					out = append(out, exprToken{kind: tokBool, val: word})
				case "null", "nil":
					out = append(out, exprToken{kind: tokNull, val: word})
				case "contains":
					out = append(out, exprToken{kind: tokContains, val: word})
				case "in":
					out = append(out, exprToken{kind: tokIn, val: word})
				default:
					out = append(out, exprToken{kind: tokIdent, val: word})
				}
			} else {
				return nil, fmt.Errorf("%w: unexpected character %q", ErrExpressionInvalid, r)
			}
		}
	}
	out = append(out, exprToken{kind: tokEOF})
	return out, nil
}

func isIdentStart(r rune) bool {
	return unicode.IsLetter(r) || r == '_' || r == '+'
}

func isIdentPart(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' || r == '-' || r == '+'
}

type exprParser struct {
	tokens []exprToken
	pos    int
	refs   [][]string
}

func (p *exprParser) peek() exprToken {
	if p.pos >= len(p.tokens) {
		return exprToken{kind: tokEOF}
	}
	return p.tokens[p.pos]
}

func (p *exprParser) next() exprToken {
	t := p.peek()
	if p.pos < len(p.tokens) {
		p.pos++
	}
	return t
}

type astNode interface {
	eval(ctx map[string]any) (any, error)
}

type litNode struct{ val any }

func (n litNode) eval(_ map[string]any) (any, error) { return n.val, nil }

type listNode struct{ items []astNode }

func (n listNode) eval(ctx map[string]any) (any, error) {
	out := make([]any, 0, len(n.items))
	for _, it := range n.items {
		v, err := it.eval(ctx)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, nil
}

type pathNode struct{ parts []string }

func (n pathNode) eval(ctx map[string]any) (any, error) {
	v, ok := resolvePath(ctx, n.parts)
	if !ok {
		return nil, fmt.Errorf("%w: missing variable %q", ErrExpressionInvalid, strings.Join(n.parts, "."))
	}
	return v, nil
}

type unaryNode struct {
	op    tokenKind
	right astNode
}

func (n unaryNode) eval(ctx map[string]any) (any, error) {
	rv, err := n.right.eval(ctx)
	if err != nil {
		return nil, err
	}
	switch n.op {
	case tokNot:
		return !toBool(rv), nil
	case tokMinus:
		num, ok := toFloat(rv)
		if !ok {
			return nil, fmt.Errorf("%w: cannot negate non-numeric value", ErrExpressionInvalid)
		}
		return -num, nil
	}
	return nil, nil
}

type binaryNode struct {
	op    tokenKind
	left  astNode
	right astNode
}

func (n binaryNode) eval(ctx map[string]any) (any, error) {
	if n.op == tokAnd {
		lv, err := n.left.eval(ctx)
		if err != nil {
			return nil, err
		}
		if !toBool(lv) {
			return false, nil
		}
		rv, err := n.right.eval(ctx)
		if err != nil {
			return nil, err
		}
		return toBool(rv), nil
	}
	if n.op == tokOr {
		lv, err := n.left.eval(ctx)
		if err != nil {
			return nil, err
		}
		if toBool(lv) {
			return true, nil
		}
		rv, err := n.right.eval(ctx)
		if err != nil {
			return nil, err
		}
		return toBool(rv), nil
	}

	lv, err := n.left.eval(ctx)
	if err != nil {
		return nil, err
	}
	rv, err := n.right.eval(ctx)
	if err != nil {
		return nil, err
	}

	switch n.op {
	case tokEq:
		return valuesEqual(lv, rv), nil
	case tokNeq:
		return !valuesEqual(lv, rv), nil
	case tokLt, tokLte, tokGt, tokGte:
		ln, lok := toFloat(lv)
		rn, rok := toFloat(rv)
		if !lok || !rok {
			ls, rs := fmt.Sprintf("%v", lv), fmt.Sprintf("%v", rv)
			switch n.op {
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
		switch n.op {
		case tokLt:
			return ln < rn, nil
		case tokLte:
			return ln <= rn, nil
		case tokGt:
			return ln > rn, nil
		case tokGte:
			return ln >= rn, nil
		}
	case tokContains:
		ls := strings.ToLower(fmt.Sprintf("%v", lv))
		rs := strings.ToLower(fmt.Sprintf("%v", rv))
		return strings.Contains(ls, rs), nil
	case tokIn:
		if arr, ok := rv.([]any); ok {
			for _, it := range arr {
				if valuesEqual(lv, it) {
					return true, nil
				}
			}
			return false, nil
		}
		return strings.Contains(strings.ToLower(fmt.Sprintf("%v", rv)), strings.ToLower(fmt.Sprintf("%v", lv))), nil
	}
	return nil, nil
}

func (p *exprParser) parseOr() (astNode, error) {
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

func (p *exprParser) parseAnd() (astNode, error) {
	left, err := p.parseComparison()
	if err != nil {
		return nil, err
	}
	for p.peek().kind == tokAnd {
		p.next()
		right, err := p.parseComparison()
		if err != nil {
			return nil, err
		}
		left = binaryNode{op: tokAnd, left: left, right: right}
	}
	return left, nil
}

func (p *exprParser) parseComparison() (astNode, error) {
	left, err := p.parseUnary()
	if err != nil {
		return nil, err
	}
	for {
		k := p.peek().kind
		if k != tokEq && k != tokNeq && k != tokLt && k != tokLte && k != tokGt && k != tokGte && k != tokContains && k != tokIn {
			break
		}
		p.next()
		right, err := p.parseUnary()
		if err != nil {
			return nil, err
		}
		left = binaryNode{op: k, left: left, right: right}
	}
	return left, nil
}

func (p *exprParser) parseUnary() (astNode, error) {
	k := p.peek().kind
	if k == tokNot || k == tokMinus {
		p.next()
		r, err := p.parseUnary()
		if err != nil {
			return nil, err
		}
		return unaryNode{op: k, right: r}, nil
	}
	return p.parsePrimary()
}

func (p *exprParser) parsePrimary() (astNode, error) {
	t := p.next()
	switch t.kind {
	case tokNumber:
		f, err := strconv.ParseFloat(t.val, 64)
		if err != nil {
			return nil, fmt.Errorf("%w: invalid number %q", ErrExpressionInvalid, t.val)
		}
		return litNode{val: f}, nil
	case tokString:
		return litNode{val: t.val}, nil
	case tokBool:
		return litNode{val: t.val == "true"}, nil
	case tokNull:
		return litNode{val: nil}, nil
	case tokLParen:
		inner, err := p.parseOr()
		if err != nil {
			return nil, err
		}
		if p.next().kind != tokRParen {
			return nil, fmt.Errorf("%w: missing closing ')'", ErrExpressionInvalid)
		}
		return inner, nil
	case tokLBracket:
		var items []astNode
		if p.peek().kind != tokRBracket {
			for {
				it, err := p.parseOr()
				if err != nil {
					return nil, err
				}
				items = append(items, it)
				if p.peek().kind == tokComma {
					p.next()
					continue
				}
				break
			}
		}
		if p.next().kind != tokRBracket {
			return nil, fmt.Errorf("%w: missing closing ']'", ErrExpressionInvalid)
		}
		return listNode{items: items}, nil
	case tokIdent:
		parts := []string{t.val}
		for p.peek().kind == tokDot {
			p.next()
			seg := p.next()
			if seg.kind != tokIdent && seg.kind != tokNumber && seg.kind != tokBool {
				return nil, fmt.Errorf("%w: expected identifier after '.'", ErrExpressionInvalid)
			}
			parts = append(parts, seg.val)
		}
		p.refs = append(p.refs, parts)
		return pathNode{parts: parts}, nil
	default:
		return nil, fmt.Errorf("%w: unexpected token %q", ErrExpressionInvalid, t.val)
	}
}

func parseAndCollectRefs(rawExpr string) (astNode, [][]string, error) {
	inner := unwrapMustache(rawExpr)
	if strings.TrimSpace(inner) == "" {
		return nil, nil, fmt.Errorf("%w: empty expression", ErrExpressionInvalid)
	}
	toks, err := tokenizeExpr(inner)
	if err != nil {
		return nil, nil, err
	}
	p := &exprParser{tokens: toks}
	ast, err := p.parseOr()
	if err != nil {
		return nil, nil, err
	}
	if p.peek().kind != tokEOF {
		return nil, nil, fmt.Errorf("%w: unexpected trailing token %q", ErrExpressionInvalid, p.peek().val)
	}
	return ast, p.refs, nil
}

func unwrapMustache(s string) string {
	t := strings.TrimSpace(s)
	if strings.HasPrefix(t, "{{") && strings.HasSuffix(t, "}}") {
		return strings.TrimSpace(t[2 : len(t)-2])
	}
	return t
}

// scanMustacheSpans scans raw for balanced, non-nested {{ ... }} template spans.
// It rejects unmatched '}}', unclosed '{{', nested '{{' inside an open tag, and reversed '}} {{'.
func scanMustacheSpans(raw string) ([]string, error) {
	var spans []string
	inTag := false
	tagStart := -1
	braceDepth := 0
	for i := 0; i < len(raw); {
		if !inTag {
			if strings.HasPrefix(raw[i:], "{{") {
				inTag = true
				tagStart = i + 2
				i += 2
				continue
			}
			if raw[i] == '{' {
				braceDepth++
				i++
				continue
			}
			if raw[i] == '}' {
				if braceDepth > 0 {
					braceDepth--
					i++
					continue
				}
				if strings.HasPrefix(raw[i:], "}}") {
					return nil, fmt.Errorf("%w: unmatched '}}' in %q", ErrExpressionInvalid, raw)
				}
			}
			i++
			continue
		}
		// Inside {{ ... }}: skip string literals so braces inside quotes don't confuse nesting.
		ch := raw[i]
		if ch == '"' || ch == '\'' {
			q := ch
			i++
			for i < len(raw) {
				if raw[i] == '\\' && i+1 < len(raw) {
					i += 2
					continue
				}
				if raw[i] == q {
					i++
					break
				}
				i++
			}
			continue
		}
		if strings.HasPrefix(raw[i:], "{{") {
			return nil, fmt.Errorf("%w: nested or unclosed '{{' in %q", ErrExpressionInvalid, raw)
		}
		if strings.HasPrefix(raw[i:], "}}") {
			spans = append(spans, raw[tagStart:i])
			inTag = false
			tagStart = -1
			i += 2
			continue
		}
		i++
	}
	if inTag {
		return nil, fmt.Errorf("%w: unclosed '{{' in %q", ErrExpressionInvalid, raw)
	}
	return spans, nil
}

func ValidateTemplateReferences(raw string, upstreamNodeIDs map[string]bool) error {
	spans, err := scanMustacheSpans(raw)
	if err != nil {
		return err
	}
	for _, inner := range spans {
		if strings.HasPrefix(strings.TrimSpace(inner), "vault://") {
			continue
		}
		if err := validateSingleExprRefs(inner, upstreamNodeIDs); err != nil {
			return err
		}
	}
	return nil
}

func ValidateBooleanExpr(raw string, upstreamNodeIDs map[string]bool) error {
	if strings.Contains(raw, "{{") || strings.Contains(raw, "}}") {
		if _, err := scanMustacheSpans(raw); err != nil {
			return err
		}
	}
	return validateSingleExprRefs(raw, upstreamNodeIDs)
}

func validateSingleExprRefs(expr string, upstreamNodeIDs map[string]bool) error {
	_, refs, err := parseAndCollectRefs(expr)
	if err != nil {
		return err
	}
	for _, parts := range refs {
		if len(parts) == 0 {
			continue
		}
		root := parts[0]
		if root == "steps" && len(parts) >= 2 {
			nodeRef := parts[1]
			if !upstreamNodeIDs[nodeRef] {
				return fmt.Errorf("%w: unknown upstream node %q", ErrExpressionInvalid, nodeRef)
			}
			continue
		}
		if builtinExprRoots[root] {
			continue
		}
		if !upstreamNodeIDs[root] {
			return fmt.Errorf("%w: unknown upstream node or variable %q", ErrExpressionInvalid, root)
		}
	}
	return nil
}

func EvalExpr(expr string, vars map[string]any) (any, error) {
	ast, _, err := parseAndCollectRefs(expr)
	if err != nil {
		return nil, err
	}
	return ast.eval(vars)
}

func EvalBool(expr string, vars map[string]any) (bool, error) {
	val, err := EvalExpr(expr, vars)
	if err != nil {
		return false, err
	}
	return toBool(val), nil
}

func InterpolateString(tmpl string, vars map[string]any) (string, error) {
	if _, err := scanMustacheSpans(tmpl); err != nil {
		return "", err
	}
	if !strings.Contains(tmpl, "{{") {
		return tmpl, nil
	}
	var firstErr error
	res := reMustache.ReplaceAllStringFunc(tmpl, func(match string) string {
		if firstErr != nil {
			return ""
		}
		inner := strings.TrimSpace(match[2 : len(match)-2])
		if strings.HasPrefix(inner, "vault://") {
			return match
		}
		v, err := EvalExpr(inner, vars)
		if err != nil {
			firstErr = err
			return ""
		}
		if v == nil {
			return ""
		}
		return fmt.Sprintf("%v", v)
	})
	if firstErr != nil {
		return "", firstErr
	}
	return res, nil
}

func InterpolateParams(params map[string]any, vars map[string]any) (map[string]any, error) {
	if params == nil {
		return map[string]any{}, nil
	}
	out := make(map[string]any, len(params))
	for k, v := range params {
		iv, err := interpolateAny(k, v, vars)
		if err != nil {
			return nil, err
		}
		out[k] = iv
	}
	return out, nil
}

func interpolateAny(key string, v any, vars map[string]any) (any, error) {
	// Skip evaluating raw expression strings stored in branch/batch/artifact expression fields
	switch key {
	case "expression", "expr", "cases", "itemsExpr", "rowsExpr", "jsonSchemaHint":
		return v, nil
	}
	switch x := v.(type) {
	case string:
		return InterpolateString(x, vars)
	case []any:
		arr := make([]any, len(x))
		for i, item := range x {
			iv, err := interpolateAny("", item, vars)
			if err != nil {
				return nil, err
			}
			arr[i] = iv
		}
		return arr, nil
	case map[string]any:
		m := make(map[string]any, len(x))
		for mk, mv := range x {
			iv, err := interpolateAny(mk, mv, vars)
			if err != nil {
				return nil, err
			}
			m[mk] = iv
		}
		return m, nil
	default:
		return v, nil
	}
}

func resolvePath(ctx map[string]any, parts []string) (any, bool) {
	var cur any = ctx
	for _, seg := range parts {
		m, ok := cur.(map[string]any)
		if !ok {
			rv := reflect.ValueOf(cur)
			if rv.Kind() == reflect.Map {
				val := rv.MapIndex(reflect.ValueOf(seg))
				if !val.IsValid() {
					return nil, false
				}
				cur = val.Interface()
				continue
			}
			return nil, false
		}
		nxt, exists := m[seg]
		if !exists {
			// Try snake_case <-> camelCase lookup
			alt := toggleCamelSnake(seg)
			if alt != "" {
				if nxt2, ex2 := m[alt]; ex2 {
					cur = nxt2
					continue
				}
			}
			return nil, false
		}
		cur = nxt
	}
	return cur, true
}

func toggleCamelSnake(s string) string {
	if strings.Contains(s, "_") {
		parts := strings.Split(s, "_")
		for i := 1; i < len(parts); i++ {
			if len(parts[i]) > 0 {
				parts[i] = strings.ToUpper(parts[i][:1]) + parts[i][1:]
			}
		}
		return strings.Join(parts, "")
	}
	var sb strings.Builder
	for i, r := range s {
		if unicode.IsUpper(r) && i > 0 {
			sb.WriteByte('_')
		}
		sb.WriteRune(unicode.ToLower(r))
	}
	return sb.String()
}

func toBool(v any) bool {
	if v == nil {
		return false
	}
	switch x := v.(type) {
	case bool:
		return x
	case float64:
		return x != 0
	case int:
		return x != 0
	case int64:
		return x != 0
	case string:
		t := strings.TrimSpace(strings.ToLower(x))
		return t != "" && t != "false" && t != "0"
	default:
		rv := reflect.ValueOf(v)
		if rv.Kind() == reflect.Slice || rv.Kind() == reflect.Map {
			return rv.Len() > 0
		}
		return true
	}
}

func toFloat(v any) (float64, bool) {
	switch x := v.(type) {
	case float64:
		return x, true
	case float32:
		return float64(x), true
	case int:
		return float64(x), true
	case int64:
		return float64(x), true
	case string:
		f, err := strconv.ParseFloat(strings.TrimSpace(x), 64)
		return f, err == nil
	default:
		return 0, false
	}
}

func valuesEqual(a, b any) bool {
	if af, aok := toFloat(a); aok {
		if bf, bok := toFloat(b); bok {
			return af == bf
		}
	}
	if ab, ok := a.(bool); ok {
		if bb, ok2 := b.(bool); ok2 {
			return ab == bb
		}
	}
	return fmt.Sprintf("%v", a) == fmt.Sprintf("%v", b)
}
