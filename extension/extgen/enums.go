package extgen

import (
	"fmt"
	"go/ast"
	"go/token"
	"math"
	"strconv"
	"strings"
	"unicode"
)

// collectConsts records every exported constant whose type is a named type
// declared in this package, following Go's implicit repetition of the
// previous type and expression inside a const block.
func (l *loader) collectConsts(gen *ast.GenDecl) {
	var typ ast.Expr
	var values []ast.Expr
	for index, spec := range gen.Specs {
		value := spec.(*ast.ValueSpec)
		if value.Type != nil || len(value.Values) > 0 {
			typ, values = value.Type, value.Values
		}
		for position, ident := range value.Names {
			if !ident.IsExported() || position >= len(values) {
				continue
			}
			expr := values[position]
			name := ""
			switch {
			case typ != nil:
				if local, ok := typ.(*ast.Ident); ok {
					name = local.Name
				}
			default:
				// const Fast = Mode("fast")
				if call, ok := expr.(*ast.CallExpr); ok && len(call.Args) == 1 {
					if local, ok := call.Fun.(*ast.Ident); ok {
						name, expr = local.Name, call.Args[0]
					}
				}
			}
			if name != "" {
				l.consts[name] = append(l.consts[name], constDecl{name: ident.Name, value: expr, iota: int64(index)})
			}
		}
	}
}

// enum returns the enum for a named type with exported constants, or nil
// when its underlying type cannot be an enum.
func (l *loader) enum(name, where string) (*enumType, error) {
	if enum := l.enums[name]; enum != nil {
		return enum, nil
	}
	underlying, ok := l.specs[name].Type.(*ast.Ident)
	if !ok || l.specs[underlying.Name] != nil {
		return nil, nil
	}
	base, unsigned := kString, false
	switch underlying.Name {
	case "string":
	case "int":
		base = kInt
	case "int32":
		base = kInt32
	case "int64":
		base = kInt64
	case "uint":
		base, unsigned = kUint, true
	case "uint32":
		base, unsigned = kUint32, true
	case "uint64":
		base, unsigned = kUint64, true
	default:
		return nil, nil
	}
	if reservedTypeNames[name] {
		return nil, fmt.Errorf("extgen: %s: the name clashes with a Swift, Kotlin or Java built-in type; rename the Go type", name)
	}
	enum := &enumType{name: name, base: base}
	seen := map[string]bool{}
	for _, constant := range l.consts[name] {
		value := enumValue{goName: constant.name}
		key := ""
		if base == kString {
			text, err := constString(constant.value)
			if err != nil {
				return nil, fmt.Errorf("extgen: %s: constant %s: %v", where, constant.name, err)
			}
			value.text, key = text, "s"+text
		} else {
			number, err := constInt(constant.value, constant.iota)
			if err != nil {
				return nil, fmt.Errorf("extgen: %s: constant %s: %v", where, constant.name, err)
			}
			if unsigned && number < 0 || base == kInt32 && (number < math.MinInt32 || number > math.MaxInt32) || base == kUint32 && number > math.MaxUint32 {
				return nil, fmt.Errorf("extgen: %s: constant %s is out of range for %s", where, constant.name, underlying.Name)
			}
			value.number, key = number, "n"+strconv.FormatInt(number, 10)
		}
		// An alias for an existing value adds no case.
		if !seen[key] {
			seen[key] = true
			enum.values = append(enum.values, value)
		}
	}
	if err := checkCaseNames(enum); err != nil {
		return nil, fmt.Errorf("extgen: %s: %v", where, err)
	}
	l.enums[name] = enum
	return enum, nil
}

// constString evaluates a string constant expression.
func constString(expr ast.Expr) (string, error) {
	switch node := expr.(type) {
	case *ast.ParenExpr:
		return constString(node.X)
	case *ast.BasicLit:
		if node.Kind == token.STRING {
			return strconv.Unquote(node.Value)
		}
	case *ast.BinaryExpr:
		if node.Op == token.ADD {
			first, err := constString(node.X)
			if err != nil {
				return "", err
			}
			second, err := constString(node.Y)
			return first + second, err
		}
	}
	return "", fmt.Errorf("extgen cannot evaluate %s; use a string literal", exprString(expr))
}

// constInt evaluates an integer constant expression in which iota is the
// constant's position in its block.
func constInt(expr ast.Expr, iota int64) (int64, error) {
	switch node := expr.(type) {
	case *ast.ParenExpr:
		return constInt(node.X, iota)
	case *ast.BasicLit:
		if node.Kind == token.INT {
			return strconv.ParseInt(strings.ReplaceAll(node.Value, "_", ""), 0, 64)
		}
	case *ast.Ident:
		if node.Name == "iota" {
			return iota, nil
		}
	case *ast.UnaryExpr:
		value, err := constInt(node.X, iota)
		switch node.Op {
		case token.SUB:
			return -value, err
		case token.ADD:
			return value, err
		}
	case *ast.BinaryExpr:
		first, err := constInt(node.X, iota)
		if err != nil {
			return 0, err
		}
		second, err := constInt(node.Y, iota)
		if err != nil {
			return 0, err
		}
		switch node.Op {
		case token.ADD:
			return first + second, nil
		case token.SUB:
			return first - second, nil
		case token.MUL:
			return first * second, nil
		case token.QUO:
			if second != 0 {
				return first / second, nil
			}
		case token.SHL:
			if second >= 0 && second < 63 {
				return first << second, nil
			}
		case token.OR:
			return first | second, nil
		}
	}
	return 0, fmt.Errorf("extgen cannot evaluate %s; use an integer literal or an expression of iota", exprString(expr))
}

// caseBase strips the enum's type name from a constant name when the rest
// starts a new word: ModeFast becomes Fast, Modest stays Modest.
func caseBase(enum *enumType, goName string) string {
	if rest, found := strings.CutPrefix(goName, enum.name); found && rest != "" {
		if unicode.IsUpper([]rune(rest)[0]) {
			return rest
		}
	}
	return goName
}

// swiftCase is the Swift case name of an enum value.
func swiftCase(enum *enumType, value enumValue) string {
	return swiftName(caseBase(enum, value.goName))
}

// constantCase is the Kotlin and Java entry name of an enum value:
// HTTPStatus becomes HTTP_STATUS and ModeFast becomes FAST.
func constantCase(enum *enumType, value enumValue) string {
	runes := []rune(caseBase(enum, value.goName))
	var b strings.Builder
	for index, r := range runes {
		if index > 0 && unicode.IsUpper(r) {
			previous := runes[index-1]
			nextLower := index+1 < len(runes) && unicode.IsLower(runes[index+1])
			if unicode.IsLower(previous) || unicode.IsDigit(previous) || unicode.IsUpper(previous) && nextLower {
				b.WriteByte('_')
			}
		}
		b.WriteRune(unicode.ToUpper(r))
	}
	return b.String()
}

// checkCaseNames rejects enums whose constants collide after renaming.
func checkCaseNames(enum *enumType) error {
	swift, constant := map[string]string{}, map[string]string{}
	for _, value := range enum.values {
		if other, taken := swift[swiftCase(enum, value)]; taken {
			return fmt.Errorf("constants %s and %s both map to Swift case %s", other, value.goName, swiftCase(enum, value))
		}
		swift[swiftCase(enum, value)] = value.goName
		if other, taken := constant[constantCase(enum, value)]; taken {
			return fmt.Errorf("constants %s and %s both map to entry %s", other, value.goName, constantCase(enum, value))
		}
		constant[constantCase(enum, value)] = value.goName
	}
	return nil
}
