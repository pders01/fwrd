package lua

import (
	"regexp"
	"strings"

	lua "github.com/yuin/gopher-lua"
)

// registerRegex exposes regex.match(pattern, subject) which returns the
// first capture group when the pattern matches, the whole match when
// the pattern has no capture groups, or nil when there is no match.
//
// Go's regexp/syntax (RE2) is used, not Lua patterns. Plugin authors
// targeting fwrd should write Go-flavoured regexes.
func registerRegex(L *lua.LState) {
	// The plugin admission gate serializes this state's calls. Keep a small
	// per-state cache, released on reload, and never retain large subjects via
	// pattern substrings.
	const maxPatterns = 64
	cache := make(map[string]*regexp.Regexp)
	tbl := L.NewTable()
	L.SetField(tbl, "match", L.NewFunction(func(L *lua.LState) int {
		pattern := L.CheckString(1)
		subject := L.CheckString(2)
		re := cache[pattern]
		if re == nil {
			compiled, err := regexp.Compile(strings.Clone(pattern))
			if err != nil {
				L.Push(lua.LNil)
				L.Push(lua.LString(err.Error()))
				return 2
			}
			re = compiled
			if len(pattern) <= 4096 {
				if len(cache) >= maxPatterns {
					clear(cache)
				}
				cache[re.String()] = re
			}
		}
		matches := re.FindStringSubmatch(subject)
		if matches == nil {
			L.Push(lua.LNil)
			return 1
		}
		if len(matches) > 1 {
			L.Push(lua.LString(matches[1]))
		} else {
			L.Push(lua.LString(matches[0]))
		}
		return 1
	}))
	L.SetGlobal("regex", tbl)
}
