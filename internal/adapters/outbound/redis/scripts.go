package redis

import (
	_ "embed"

	goredis "github.com/redis/go-redis/v9"
)

//go:embed lua/update_location.lua
var updateLocationLua string

//go:embed lua/set_availability.lua
var setAvailabilityLua string

var (
	updateLocationScript  = goredis.NewScript(updateLocationLua)
	setAvailabilityScript = goredis.NewScript(setAvailabilityLua)
)
