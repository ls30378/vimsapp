package plugin

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"

	lua "github.com/yuin/gopher-lua"
)

const (
	maxDepth  = 16       // of tables in tables, which also stops a table that contains itself
	maxFuncs  = 1000     // functions a plugin can hand to the app
	maxString = 16 << 20 // bytes string.rep and table.concat may make
)

// allowed is everything a plugin gets from Lua itself: computing, and telling the time.
var allowed = map[string][]string{
	"": {"_G", "_VERSION", "assert", "error", "getmetatable", "ipairs", "next", "pairs", "pcall", "rawequal", "rawget",
		"rawset", "select", "setmetatable", "tonumber", "tostring", "type", "unpack", "xpcall"},
	"string": {"byte", "char", "find", "format", "gmatch", "gsub", "len", "lower", "match", "rep", "reverse", "sub", "upper"},
	"table":  {"concat", "getn", "insert", "maxn", "remove", "sort"},
	"math": {"abs", "acos", "asin", "atan", "atan2", "ceil", "cos", "cosh", "deg", "exp", "floor", "fmod", "frexp", "huge",
		"ldexp", "log", "log10", "max", "min", "mod", "modf", "pi", "pow", "rad", "random", "randomseed", "sin", "sinh", "sqrt", "tan", "tanh"},
	"os": {"clock", "date", "difftime", "time"},
}

// newState is a Lua state with only what allowed lists.
func newState() *lua.LState {
	l := lua.NewState(lua.Options{SkipOpenLibs: true, CallStackSize: 200, RegistrySize: 1024, RegistryMaxSize: 64 * 1024})
	open := map[string]lua.LGFunction{"": lua.OpenBase, "string": lua.OpenString, "table": lua.OpenTable, "math": lua.OpenMath, "os": lua.OpenOs}
	for _, name := range []string{"", "string", "table", "math", "os"} {
		l.Push(l.NewFunction(open[name]))
		l.Push(lua.LString(name))
		l.Call(1, 0)
	}
	globals := l.G.Global
	for name, keep := range allowed {
		if name != "" {
			only(globals.RawGetString(name).(*lua.LTable), keep)
		}
	}
	only(globals, append([]string{"string", "table", "math", "os"}, allowed[""]...))
	str := globals.RawGetString("string").(*lua.LTable)
	str.RawSetString("rep", l.NewFunction(func(l *lua.LState) int {
		s, n := l.CheckString(1), l.CheckInt(2)
		if n > 0 && len(s) > maxString/n {
			l.RaiseError("string.rep: the result would be too long")
		}
		l.Push(lua.LString(strings.Repeat(s, max(0, n))))
		return 1
	}))
	str.RawSetString("__index", str) // it is also the metatable of strings, for s:upper()
	tab := globals.RawGetString("table").(*lua.LTable)
	concat := tab.RawGetString("concat")
	tab.RawSetString("concat", l.NewFunction(func(l *lua.LState) int {
		t, sep := l.CheckTable(1), l.OptString(2, "")
		from, to := l.OptInt(3, 1), l.OptInt(4, t.Len())
		for i, size := from, 0; i <= to; i++ {
			v := t.RawGetInt(i)
			if v == lua.LNil {
				break // the real one reports it
			}
			if size += len(lua.LVAsString(v)) + len(sep); size > maxString {
				l.RaiseError("table.concat: the result would be too long")
			}
		}
		n := l.GetTop()
		l.Insert(concat, 1)
		l.Call(n, 1)
		return 1
	}))
	return l
}

func only(t *lua.LTable, keep []string) {
	want := map[string]bool{}
	for _, k := range keep {
		want[k] = true
	}
	var drop []lua.LValue
	t.ForEach(func(k, _ lua.LValue) {
		if s, ok := k.(lua.LString); !ok || !want[string(s)] {
			drop = append(drop, k)
		}
	})
	for _, k := range drop {
		t.RawSet(k, lua.LNil)
	}
}

// toJSON turns a Lua value into what json.Marshal takes. A table with the keys 1 to n is a
// list; any other, also an empty one, is an object. fn gets each function's number.
func toJSON(v lua.LValue, depth int, fn func(*lua.LFunction) (int, error)) (any, error) {
	switch v := v.(type) {
	case *lua.LNilType:
		return nil, nil
	case lua.LBool:
		return bool(v), nil
	case lua.LString:
		return string(v), nil
	case lua.LNumber:
		if math.IsNaN(float64(v)) || math.IsInf(float64(v), 0) {
			return nil, errors.New("a number is not finite")
		}
		return float64(v), nil
	case *lua.LFunction:
		n, err := fn(v)
		return map[string]int{"$fn": n}, err
	case *lua.LTable:
		if depth >= maxDepth {
			return nil, errors.New("tables are nested too deep, or a table contains itself")
		}
		var err error
		n, count := v.Len(), 0
		obj := map[string]any{}
		v.ForEach(func(k, val lua.LValue) {
			count++
			if err == nil {
				obj[k.String()], err = toJSON(val, depth+1, fn)
			}
		})
		if err != nil || n == 0 || n != count {
			return obj, err
		}
		list := make([]any, n)
		for i := range list {
			list[i] = obj[lua.LNumber(i+1).String()]
		}
		return list, nil
	}
	return nil, fmt.Errorf("a %s can't be sent to the app", v.Type())
}

func fromJSON(l *lua.LState, raw json.RawMessage) (lua.LValue, error) {
	d := json.NewDecoder(bytes.NewReader(raw))
	var v any
	if err := d.Decode(&v); err != nil {
		return nil, err
	}
	return toLua(l, v), nil
}

func toLua(l *lua.LState, v any) lua.LValue {
	switch v := v.(type) {
	case bool:
		return lua.LBool(v)
	case float64:
		return lua.LNumber(v)
	case string:
		return lua.LString(v)
	case []any:
		t := l.CreateTable(len(v), 0)
		for i, x := range v {
			t.RawSetInt(i+1, toLua(l, x))
		}
		return t
	case map[string]any:
		t := l.CreateTable(0, len(v))
		for k, x := range v {
			t.RawSetString(k, toLua(l, x))
		}
		return t
	}
	return lua.LNil
}
