package testctor

import (
	"github.com/Kaikei-e/Nayutar/core/sim"
	"github.com/Kaikei-e/Nayutar/core/store"
)

type Hooks struct {
	NewStore        func(inner store.Store, opts any, rng sim.Rand) (any, error)
	NewLocalKeyRing func(primaryKekID string, keys map[string][]byte, rng sim.Rand) (any, error)
	LoadKeyRing     func(disk sim.Disk, path, primaryKekID string, rng sim.Rand) (any, error)
}

var hooks Hooks

func Register(h Hooks) {
	if hooks.NewStore != nil {
		panic("testctor: hooks already registered")
	}
	hooks = h
}

func NewStore(inner store.Store, opts any, rng sim.Rand) (any, error) {
	return hooks.NewStore(inner, opts, rng)
}

func NewLocalKeyRing(primaryKekID string, keys map[string][]byte, rng sim.Rand) (any, error) {
	return hooks.NewLocalKeyRing(primaryKekID, keys, rng)
}

func LoadKeyRing(disk sim.Disk, path, primaryKekID string, rng sim.Rand) (any, error) {
	return hooks.LoadKeyRing(disk, path, primaryKekID, rng)
}
