package redis

import (
	_ "embed"
)

var (
	//go:embed getorsetscript.lua
	getOrSetLuaScript string
	getOrSetScript    = NewScript(getOrSetLuaScript)

	//go:embed compareandswapscript.lua
	compareAndSwapLuaScript string
	compareAndSwapscript    = NewScript(compareAndSwapLuaScript)

	//go:embed compareanddelscript.lua
	compareAndDelLuaScript string
	compareAndDelscript    = NewScript(compareAndDelLuaScript)

	//go:embed zcomparehigherscript.lua
	zCompareHigherLuaScript string
	zCompareHigherScript    = NewScript(zCompareHigherLuaScript)

	//go:embed markdirtyluascript.lua
	markDirtyLua    string
	markDirtyScript = NewScript(markDirtyLua)

	//go:embed claimdirty.lua
	claimDirtyLua    string
	claimDirtyScript = NewScript(claimDirtyLua)

	//go:embed finishdirty.lua
	finishDirtyLua    string
	finishDirtyScript = NewScript(finishDirtyLua)

	//go:embed discarddirty.lua
	discardDirtyLua    string
	discardDirtyScript = NewScript(discardDirtyLua)

	//go:embed retrydeaddirty.lua
	retryDeadDirtyLua    string
	retryDeadDirtyScript = NewScript(retryDeadDirtyLua)
)
