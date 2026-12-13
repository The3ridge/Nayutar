package crypto

import (
	"github.com/Kaikei-e/Nayutar/core/sim"
	"github.com/Kaikei-e/Nayutar/core/store"
	"github.com/Kaikei-e/Nayutar/core/store/crypto/internal/testctor"
)

func init() {
	testctor.Register(testctor.Hooks{
		NewStore: func(inner store.Store, opts any, rng sim.Rand) (any, error) {
			return newWithRand(inner, opts.(Options), rng)
		},
		NewLocalKeyRing: func(primaryKekID string, keys map[string][]byte, rng sim.Rand) (any, error) {
			return newLocalKeyRingWithRand(primaryKekID, keys, rng)
		},
		LoadKeyRing: func(disk sim.Disk, path, primaryKekID string, rng sim.Rand) (any, error) {
			return loadKeyRingWithRand(disk, path, primaryKekID, rng)
		},
	})
}
