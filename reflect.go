package structpages

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/url"
	"reflect"
	"runtime"
	"strings"
	"sync"
)

// methodInfo holds extracted information about a method expression or function
type methodInfo struct {
	methodName       string
	receiverType     reflect.Type // nil for bound methods and standalone functions
	receiverPkgPath  string       // for bound methods: the receiver type's package path
	receiverTypeName string       // for bound methods: the receiver type's name, "T[...]" if generic
	packageName      string       // short package name, for standalone functions
	isBound          bool
	isFunction       bool // true for standalone functions (not methods)

	// fnIDs is a standalone function's element id, raw and as a selector,
	// computed on first use. It depends only on the package and function
	// names, never on a page tree, so it lives here, cached once per
	// function for the process (see functionID).
	fnIDsOnce sync.Once
	fnIDs     componentIDs
}

// Global cache for method info to avoid repeated runtime.FuncForPC calls
// Key: function pointer (uintptr), Value: *methodInfo
var methodInfoCache sync.Map

// extractMethodInfo extracts method information from either:
// - Unbound method expressions: Type.Method or (*Type).Method
// - Bound method values: instance.Method
// - Standalone functions: packageName.FunctionName
//
// Results are cached by function pointer for performance.
func extractMethodInfo(methodExpr any) (*methodInfo, error) {
	v := reflect.ValueOf(methodExpr)
	if v.Kind() != reflect.Func {
		return nil, errors.New("not a function")
	}

	// Check cache first
	funcPC := v.Pointer()
	if cached, ok := methodInfoCache.Load(funcPC); ok {
		return cached.(*methodInfo), nil
	}

	// Cache miss - extract method info
	fn := runtime.FuncForPC(funcPC)
	if fn == nil {
		return nil, errors.New("cannot get function info")
	}

	fullName := fn.Name()

	// Extract method name (works for both bound and unbound)
	methodName := extractMethodNameFromFullName(fullName)
	if methodName == "" {
		return nil, errors.New("failed to extract method name from expression")
	}

	funcType := v.Type()

	// Check if this is a bound method (instance.Method)
	// Bound methods have "-fm" suffix in the name (receiver already bound);
	// a package path may contain "-fm" too, so only the suffix counts
	// The number of input parameters varies based on the method's arguments
	// Method pattern in the name: "package.(*Type).Method-fm"
	isBound := strings.HasSuffix(fullName, "-fm")

	var info *methodInfo

	if isBound {
		// A bound method value's func is a closure over its receiver, which
		// reflect can't reach, so the receiver type comes from its name
		pkgPath, typeName := boundReceiverFromFuncName(fullName)
		if typeName == "" {
			return nil, fmt.Errorf("cannot extract receiver type from bound method: %s", fullName)
		}
		info = &methodInfo{
			methodName:       methodName,
			receiverPkgPath:  pkgPath,
			receiverTypeName: typeName,
			isBound:          true,
			isFunction:       false,
		}
	} else if isStandaloneFunc := !isMethodPattern(fullName); isStandaloneFunc {
		// It's a standalone function, not a method
		// Standalone functions have the pattern: "package.FunctionName"
		// Methods have the pattern: "package.(*Type).Method" or "package.Type.Method"
		info = &methodInfo{
			methodName:   methodName,
			receiverType: nil, // No receiver type
			packageName:  packageNameFromFuncName(fullName),
			isBound:      false,
			isFunction:   true,
		}
	} else {
		// Unbound method expression - extract receiver from first parameter
		if funcType.NumIn() == 0 {
			return nil, errors.New("failed to extract receiver type from method expression")
		}

		receiverType := funcType.In(0)
		if receiverType.Kind() == reflect.Pointer {
			receiverType = receiverType.Elem()
		}

		info = &methodInfo{
			methodName:   methodName,
			receiverType: receiverType,
			isBound:      false,
			isFunction:   false,
		}
	}

	// Cache the result before returning
	methodInfoCache.Store(funcPC, info)
	return info, nil
}

// extractMethodName extracts the method name from a method expression using reflection.
// It handles both unbound method expressions and bound method values.
// This is a convenience wrapper around extractMethodInfo for backward compatibility.
func extractMethodName(methodExpr any) string {
	info, err := extractMethodInfo(methodExpr)
	if err != nil {
		return ""
	}
	return info.methodName
}

// extractReceiverType extracts the receiver type from a method expression.
// Returns the receiver type (as a non-pointer type for consistency) or nil if extraction fails.
// For bound method values (instance.Method), returns nil.
// This is a convenience wrapper around extractMethodInfo for backward compatibility.
func extractReceiverType(methodExpr any) reflect.Type {
	info, err := extractMethodInfo(methodExpr)
	if err != nil {
		return nil
	}
	return info.receiverType // nil for bound methods
}

// extractMethodNameFromFullName extracts the method name from a full function name.
// Examples:
//   - "github.com/user/pkg.(*Type).Method-fm" -> "Method"
//   - "github.com/user/pkg.Type.Method" -> "Method"
//   - "main.Type.Method-fm" -> "Method"
func extractMethodNameFromFullName(fullName string) string {
	// Find the last dot
	lastDot := strings.LastIndex(fullName, ".")
	if lastDot == -1 {
		return fullName
	}

	methodName := fullName[lastDot+1:]

	// Remove "-fm" suffix if present (bound methods)
	if idx := strings.Index(methodName, "-fm"); idx != -1 {
		methodName = methodName[:idx]
	}

	return methodName
}

// packageNameFromFuncName extracts the short package name from a fully
// qualified standalone-function name. For example
// "github.com/foo/bar/pkg.Widget" → "pkg" and "main.Widget" → "main".
func packageNameFromFuncName(fullName string) string {
	seg := fullName
	if i := strings.LastIndex(seg, "/"); i != -1 {
		seg = seg[i+1:]
	}
	if i := strings.Index(seg, "."); i != -1 {
		seg = seg[:i]
	}
	return seg
}

// isMethodPattern checks if a full function name represents a method (vs standalone function).
// Method patterns: "package.(*Type).Method" or "package.Type.Method"
// Function patterns: "package.FunctionName" or "package/subpackage.FunctionName"
func isMethodPattern(fullName string) bool {
	// Find the last package separator
	lastSlash := strings.LastIndex(fullName, "/")
	remainder := fullName
	if lastSlash != -1 {
		remainder = fullName[lastSlash+1:]
	}

	// Skip the package name (first component before dot)
	firstDot := strings.Index(remainder, ".")
	if firstDot == -1 {
		return false // No dot means it's not even a valid function name
	}
	remainder = remainder[firstDot+1:]

	// Check for method patterns:
	// - "(*Type).Method" (pointer receiver)
	// - "Type.Method" (value receiver, has another dot)
	if strings.HasPrefix(remainder, "(*") {
		return true // Pointer receiver method pattern
	}

	// Check if there's another dot (indicates Type.Method pattern)
	return strings.Contains(remainder, ".")
}

// boundReceiverFromFuncName extracts the receiver type's package path and
// name from a bound method value's function name.
// Examples:
//   - "github.com/user/pkg.(*TypeName).Method-fm" -> "github.com/user/pkg", "TypeName"
//   - "github.com/user/pkg.TypeName.Method-fm" -> "github.com/user/pkg", "TypeName"
//   - "github.com/user/pkg.Gen[...].Method-fm" -> "github.com/user/pkg", "Gen[...]"
//   - "main.(*MyType).Method-fm" -> "main", "MyType"
//
// Symbol names escape the package path's last element: a "." there is
// written "%2e" ("gopkg.in/yaml%2ev3"), so the path is unescaped to
// compare with reflect.Type.PkgPath.
func boundReceiverFromFuncName(fullName string) (pkgPath, typeName string) {
	// The package path ends at the first dot after its last slash
	lastSlash := strings.LastIndex(fullName, "/")
	dotIdx := strings.Index(fullName[lastSlash+1:], ".")
	if dotIdx == -1 {
		return "", ""
	}
	dotIdx += lastSlash + 1
	pkgPath, err := url.PathUnescape(fullName[:dotIdx])
	if err != nil {
		return "", ""
	}
	remainder := fullName[dotIdx+1:]

	// Pointer receiver: (*Type).Method
	if strings.HasPrefix(remainder, "(*") {
		closeParenIdx := strings.Index(remainder, ")")
		if closeParenIdx == -1 {
			return "", ""
		}
		return pkgPath, remainder[2:closeParenIdx]
	}

	// Value receiver: Type.Method, or Type[...].Method for a generic type,
	// whose type arguments may hold dots
	end := 0
	if i := strings.IndexAny(remainder, ".["); i != -1 && remainder[i] == '[' {
		closeIdx := strings.Index(remainder, "]")
		if closeIdx == -1 {
			return "", ""
		}
		end = closeIdx + 1
	}
	dotIdx = strings.Index(remainder[end:], ".")
	if dotIdx == -1 {
		return "", ""
	}
	return pkgPath, remainder[:end+dotIdx]
}

// receiverIs reports whether t, or the type t points to, is the receiver
// type of the method info describes. A bound method value names its
// receiver by package path and type name, ignoring type arguments: its
// name says "T[...]" where reflect says "T[int]". A promoted method's
// receiver is the embedded type that declares it, not the embedding one.
func (info *methodInfo) receiverIs(t reflect.Type) bool {
	if t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if info.isBound {
		return t.PkgPath() == info.receiverPkgPath &&
			genericBase(t.Name()) == genericBase(info.receiverTypeName)
	}
	return pointerType(t) == pointerType(info.receiverType)
}

// receiverString names the receiver type by package path for error
// messages, the same way for bound values and method expressions.
func (info *methodInfo) receiverString() string {
	if info.isBound {
		return info.receiverPkgPath + "." + info.receiverTypeName
	}
	return info.receiverType.PkgPath() + "." + info.receiverType.Name()
}

// pointerType normalizes a type to its pointer variant.
// If the type is already a pointer, returns it as-is.
// Otherwise, returns a pointer to the type.
func pointerType(v reflect.Type) reflect.Type {
	if v.Kind() == reflect.Pointer {
		return v
	}
	return reflect.PointerTo(v)
}

// component interface represents a renderable component
type component interface {
	Render(context.Context, io.Writer) error
}

// isComponent checks if a method returns a component.
func isComponent(t *reflect.Method) bool {
	typ := reflect.TypeOf((*component)(nil)).Elem()
	if t.Type.NumOut() != 1 {
		return false
	}
	return t.Type.Out(0).Implements(typ)
}

// isPromotedMethod checks if a method is promoted from an embedded type.
// Promoted methods have an autogenerated wrapper that can be detected.
// See: https://github.com/golang/go/issues/73883
func isPromotedMethod(method *reflect.Method) bool {
	wPC := method.Func.Pointer()
	wFunc := runtime.FuncForPC(wPC)
	wFile, wLine := wFunc.FileLine(wPC)
	return wFile == "<autogenerated>" && wLine == 1
}

// extractError extracts an error from the last return value if it implements error.
// Returns the remaining values and the extracted error (or nil if no error).
func extractError(args []reflect.Value) ([]reflect.Value, error) {
	errorType := reflect.TypeOf((*error)(nil)).Elem()
	if len(args) >= 1 && args[len(args)-1].Type().AssignableTo(errorType) {
		i := args[len(args)-1].Interface()
		args = args[:len(args)-1]
		if i == nil {
			return args, nil
		}
		return args, i.(error)
	}
	return args, nil
}

// formatMethod formats a method for display as "ReceiverType.MethodName".
func formatMethod(method *reflect.Method) string {
	if method == nil || !method.Func.IsValid() {
		return "<nil>"
	}
	receiver := method.Type.In(0)
	if receiver.Kind() == reflect.Pointer {
		receiver = receiver.Elem()
	}
	return fmt.Sprintf("%s.%s", receiver.String(), method.Name)
}

func genericBase(name string) string {
	if i := strings.IndexByte(name, '['); i >= 0 {
		return name[:i]
	}
	return name
}
