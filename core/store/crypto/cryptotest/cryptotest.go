package cryptotest

import (
	"fmt"

	"github.com/Kaikei-e/Nayutar/core/sim"
	"github.com/Kaikei-e/Nayutar/core/store"
	"github.com/Kaikei-e/Nayutar/core/store/crypto"
	"github.com/Kaikei-e/Nayutar/core/store/crypto/internal/testctor"
)

func New(inner store.Store, opts crypto.Options, rng sim.Rand) (*crypto.EncryptedStore, error) {
	if rng == nil {
		return nil, fmt.Errorf("%w: nil rand", crypto.ErrInvalidOption)
	}
	v, err := testctor.NewStore(inner, opts, rng)
	if err != nil {
		return nil, err
	}
	return v.(*crypto.EncryptedStore), nil
}

func NewLocalKeyRing(primaryKekID string, keys map[string][]byte, rng sim.Rand) (*crypto.LocalKeyRing, error) {
	if rng == nil {
		return nil, fmt.Errorf("%w: nil rand", crypto.ErrInvalidOption)
	}
	v, err := testctor.NewLocalKeyRing(primaryKekID, keys, rng)
	if err != nil {
		return nil, err
	}
	return v.(*crypto.LocalKeyRing), nil
}

func LoadKeyRing(disk sim.Disk, path, primaryKekID string, rng sim.Rand) (*crypto.LocalKeyRing, error) {
	if rng == nil {
		return nil, fmt.Errorf("%w: nil rand", crypto.ErrInvalidOption)
	}
	v, err := testctor.LoadKeyRing(disk, path, primaryKekID, rng)
	if err != nil {
		return nil, err
	}
	return v.(*crypto.LocalKeyRing), nil
}
