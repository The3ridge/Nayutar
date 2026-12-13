package ca

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/Kaikei-e/Nayutar/core/identity"
	"github.com/Kaikei-e/Nayutar/core/sim"
	"github.com/Kaikei-e/Nayutar/core/store"
	"github.com/Kaikei-e/Nayutar/core/store/keyspace"
)

const listPageSize = 64

type SignerStore interface {
	store.Store
	ShouldEncrypt(key string) bool
}

func checkStore(st store.Store) error {
	if st == nil {
		return fmt.Errorf("%w: nil store", ErrInvalidInput)
	}
	return nil
}

func checkSignerStore(st SignerStore) error {
	if st == nil {
		return fmt.Errorf("%w: nil store", ErrInvalidInput)
	}
	return nil
}

func requireEncryptedSignerKey(st SignerStore, key string) error {
	if !st.ShouldEncrypt(key) {
		return fmt.Errorf("%w: %s", ErrUnencryptedSignerStore, key)
	}
	return nil
}

func nodeRegistryKey(node string) (string, error) {
	if err := ValidateLabel(node); err != nil {
		return "", err
	}
	k, err := (keyspace.Key{Family: keyspace.FamilyNode, Node: node}).Encode()
	if err != nil {
		return "", fmt.Errorf("%w: %v", ErrInvalidInput, err)
	}
	return k, nil
}

// GetBundle reads and decodes /sys/ca/bundle.
func GetBundle(ctx context.Context, st store.Store) (BundleRecord, bool, error) {
	if err := checkStore(st); err != nil {
		return BundleRecord{}, false, err
	}
	kv, _, err := st.Get(ctx, BundleKey, 0)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return BundleRecord{}, false, nil
		}
		return BundleRecord{}, false, err
	}
	rec, err := DecodeBundle(kv.Value, kv.ModRev)
	if err != nil {
		return BundleRecord{}, false, err
	}
	return rec, true, nil
}

// GetSigner reads and decodes /sys/ca/signers/<id>.
func GetSigner(ctx context.Context, st SignerStore, id string) (SignerRecord, bool, error) {
	if err := checkSignerStore(st); err != nil {
		return SignerRecord{}, false, err
	}
	key, err := SignerKey(id)
	if err != nil {
		return SignerRecord{}, false, err
	}
	if err := requireEncryptedSignerKey(st, key); err != nil {
		return SignerRecord{}, false, err
	}
	kv, _, err := st.Get(ctx, key, 0)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return SignerRecord{}, false, nil
		}
		return SignerRecord{}, false, err
	}
	rec, err := DecodeSigner(id, kv.Value, kv.ModRev)
	if err != nil {
		return SignerRecord{}, false, err
	}
	return rec, true, nil
}

// InitCA atomically creates the initial /sys/ca/bundle (generation 1) and active signer records.
// If root.KeyPEM is empty (offline root mode), only the intermediate signer record is written.
func InitCA(ctx context.Context, st SignerStore, td identity.TrustDomain, root, intermediate SignerMaterial) (BundleRecord, store.Rev, error) {
	if err := checkSignerStore(st); err != nil {
		return BundleRecord{}, 0, err
	}
	interKey, err := SignerKey(intermediate.ID)
	if err != nil {
		return BundleRecord{}, 0, err
	}
	if err := requireEncryptedSignerKey(st, interKey); err != nil {
		return BundleRecord{}, 0, err
	}
	rootKey, err := SignerKey(root.ID)
	if err != nil {
		return BundleRecord{}, 0, err
	}
	if err := requireEncryptedSignerKey(st, rootKey); err != nil {
		return BundleRecord{}, 0, err
	}
	if err := validateExpectedTD(td); err != nil {
		return BundleRecord{}, 0, err
	}
	if err := validateCAProfile(root.Cert, td, 1); err != nil {
		return BundleRecord{}, 0, fmt.Errorf("%w: %v", ErrInvalidIssuer, err)
	}
	if err := validateCAProfile(intermediate.Cert, td, 0); err != nil {
		return BundleRecord{}, 0, fmt.Errorf("%w: %v", ErrInvalidIssuer, err)
	}
	if root.ID == intermediate.ID {
		return BundleRecord{}, 0, fmt.Errorf("%w: root and intermediate IDs must be distinct", ErrInvalidInput)
	}
	if err := intermediate.Cert.CheckSignatureFrom(root.Cert); err != nil {
		return BundleRecord{}, 0, fmt.Errorf("%w: intermediate not signed by root", ErrInvalidIssuer)
	}
	rootEntry, err := RootEntryFromMaterial(root, 0, StateActive)
	if err != nil {
		return BundleRecord{}, 0, err
	}
	interEntry, err := IntermediateEntryFromMaterial(intermediate, 0, StateActive)
	if err != nil {
		return BundleRecord{}, 0, err
	}
	bundle := BundleRecord{
		TrustDomain:         td,
		Generation:          1,
		Roots:               []BundleRoot{rootEntry},
		ActiveIntermediates: []BundleIntermediate{interEntry},
	}
	bundleVal, err := EncodeBundle(bundle)
	if err != nil {
		return BundleRecord{}, 0, err
	}
	interRec := intermediate.ToRecord(StateActive)
	interRec.Role = RoleIntermediate
	if interRec.ChainPEM == "" {
		interRec.ChainPEM = rootEntry.CertPEM
	} else {
		chainCert, err := ParseCertificatePEM([]byte(interRec.ChainPEM))
		if err != nil || !bytes.Equal(chainCert.Raw, root.Cert.Raw) {
			return BundleRecord{}, 0, fmt.Errorf("%w: intermediate chainPEM does not match root certificate", ErrInvalidIssuer)
		}
	}
	interVal, err := EncodeSigner(interRec)
	if err != nil {
		return BundleRecord{}, 0, err
	}

	cmps := []store.Cmp{
		{Key: BundleKey, Op: store.CmpEqual, ModRev: 0},
		{Key: interKey, Op: store.CmpEqual, ModRev: 0},
	}
	ops := []store.Op{
		{Type: store.OpPut, Key: BundleKey, Value: bundleVal},
		{Type: store.OpPut, Key: interKey, Value: interVal},
	}
	if root.KeyPEM != "" {
		rootRec := root.ToRecord(StateActive)
		rootRec.Role = RoleRoot
		rootVal, err := EncodeSigner(rootRec)
		if err != nil {
			return BundleRecord{}, 0, err
		}
		cmps = append(cmps, store.Cmp{Key: rootKey, Op: store.CmpEqual, ModRev: 0})
		ops = append(ops, store.Op{Type: store.OpPut, Key: rootKey, Value: rootVal})
	}

	ok, rev, err := st.Txn(ctx, cmps, ops)
	if err != nil {
		return BundleRecord{}, 0, err
	}
	if !ok {
		return BundleRecord{}, 0, ErrConflict
	}
	bundle.ModRev = rev
	return bundle, rev, nil
}

// ApplyPrepareRoot computes the pure Phase 1 bundle transition adding newRoot in StateVerifying.
func ApplyPrepareRoot(cur BundleRecord, newRoot BundleRoot) (BundleRecord, error) {
	if err := validateExpectedTD(cur.TrustDomain); err != nil {
		return BundleRecord{}, err
	}
	if len(cur.Roots) >= MaxBundleRoots {
		return BundleRecord{}, ErrBundleFull
	}
	if err := ValidateLabel(newRoot.ID); err != nil {
		return BundleRecord{}, err
	}
	if cur.Generation < 1 || cur.Generation+1 >= maxSafeInt {
		return BundleRecord{}, fmt.Errorf("%w: generation overflow", ErrInvalidInput)
	}
	var maxOrder int64 = -RootOrderStep
	for _, r := range cur.Roots {
		if r.ID == newRoot.ID {
			return BundleRecord{}, fmt.Errorf("%w: root %q already in bundle", ErrConflict, newRoot.ID)
		}
		if r.SPKISHA256 == newRoot.SPKISHA256 {
			return BundleRecord{}, fmt.Errorf("%w: duplicate root SPKI SHA-256", ErrConflict)
		}
		if r.Order > maxOrder {
			maxOrder = r.Order
		}
	}
	nextOrder := maxOrder + RootOrderStep
	if nextOrder >= maxSafeInt {
		return BundleRecord{}, fmt.Errorf("%w: root order overflow", ErrInvalidInput)
	}
	entry := newRoot
	entry.Order = nextOrder
	entry.State = StateVerifying

	roots := make([]BundleRoot, len(cur.Roots)+1)
	copy(roots, cur.Roots)
	roots[len(cur.Roots)] = entry
	slices.SortFunc(roots, func(a, b BundleRoot) int { return cmp.Compare(a.Order, b.Order) })

	return BundleRecord{
		TrustDomain:         cur.TrustDomain,
		Generation:          cur.Generation + 1,
		Roots:               roots,
		ActiveIntermediates: slices.Clone(cur.ActiveIntermediates),
	}, nil
}

// ApplyPromoteRoot computes the pure Phase 2 bundle transition promoting newID to active and oldID to retiring.
func ApplyPromoteRoot(cur BundleRecord, oldID, newID string) (BundleRecord, error) {
	if oldID == newID {
		return BundleRecord{}, fmt.Errorf("%w: old and new root IDs must differ", ErrInvalidStateTransition)
	}
	if err := ValidateLabel(oldID); err != nil {
		return BundleRecord{}, err
	}
	if err := ValidateLabel(newID); err != nil {
		return BundleRecord{}, err
	}
	if cur.Generation < 1 || cur.Generation+1 >= maxSafeInt {
		return BundleRecord{}, fmt.Errorf("%w: generation overflow", ErrInvalidInput)
	}
	roots := slices.Clone(cur.Roots)
	oldIdx, newIdx := -1, -1
	for i, r := range roots {
		switch r.ID {
		case oldID:
			oldIdx = i
		case newID:
			newIdx = i
		}
	}
	if oldIdx < 0 || newIdx < 0 {
		return BundleRecord{}, fmt.Errorf("%w: old or new root not found in bundle", ErrInvalidStateTransition)
	}
	if roots[oldIdx].State != StateActive {
		return BundleRecord{}, fmt.Errorf("%w: old root %q state is %s, want active", ErrInvalidStateTransition, oldID, roots[oldIdx].State)
	}
	if roots[newIdx].State != StateVerifying {
		return BundleRecord{}, fmt.Errorf("%w: new root %q state is %s, want verifying", ErrInvalidStateTransition, newID, roots[newIdx].State)
	}
	roots[oldIdx].State = StateRetiring
	roots[newIdx].State = StateActive
	return BundleRecord{
		TrustDomain:         cur.TrustDomain,
		Generation:          cur.Generation + 1,
		Roots:               roots,
		ActiveIntermediates: slices.Clone(cur.ActiveIntermediates),
	}, nil
}

// ApplyPruneRoot computes the pure Phase 4 bundle transition removing a retiring root while keeping an active root.
func ApplyPruneRoot(cur BundleRecord, oldID string) (BundleRecord, error) {
	if err := ValidateLabel(oldID); err != nil {
		return BundleRecord{}, err
	}
	if len(cur.Roots) <= 1 {
		return BundleRecord{}, ErrBundleLastRoot
	}
	if cur.Generation < 1 || cur.Generation+1 >= maxSafeInt {
		return BundleRecord{}, fmt.Errorf("%w: generation overflow", ErrInvalidInput)
	}
	roots := make([]BundleRoot, 0, len(cur.Roots)-1)
	found := false
	hasActive := false
	for _, r := range cur.Roots {
		if r.ID == oldID {
			if r.State != StateRetiring {
				return BundleRecord{}, fmt.Errorf("%w: root %q state is %s, want retiring", ErrInvalidStateTransition, oldID, r.State)
			}
			found = true
			continue
		}
		if r.State == StateActive {
			hasActive = true
		}
		roots = append(roots, r)
	}
	if !found {
		return BundleRecord{}, fmt.Errorf("%w: root %q not found in bundle", ErrInvalidStateTransition, oldID)
	}
	if !hasActive {
		return BundleRecord{}, fmt.Errorf("%w: pruning %q would leave no active root", ErrInvalidStateTransition, oldID)
	}
	slices.SortFunc(roots, func(a, b BundleRoot) int { return cmp.Compare(a.Order, b.Order) })
	return BundleRecord{
		TrustDomain:         cur.TrustDomain,
		Generation:          cur.Generation + 1,
		Roots:               roots,
		ActiveIntermediates: slices.Clone(cur.ActiveIntermediates),
	}, nil
}

// ApplyPrepareIntermediate computes the pure Phase 1 bundle transition adding newInter in StateVerifying.
func ApplyPrepareIntermediate(cur BundleRecord, newInter BundleIntermediate) (BundleRecord, error) {
	if err := validateExpectedTD(cur.TrustDomain); err != nil {
		return BundleRecord{}, err
	}
	if len(cur.ActiveIntermediates) >= MaxBundleIntermediates {
		return BundleRecord{}, ErrBundleFull
	}
	if err := ValidateLabel(newInter.ID); err != nil {
		return BundleRecord{}, err
	}
	if !isLowerHexLen(newInter.SPKISHA256, sha256.Size*2, sha256.Size*2) {
		return BundleRecord{}, fmt.Errorf("%w: invalid intermediate spkiSHA256", ErrInvalidInput)
	}
	if err := validateTimestamp(newInter.NotBefore); err != nil {
		return BundleRecord{}, err
	}
	if err := validateTimestamp(newInter.NotAfter); err != nil {
		return BundleRecord{}, err
	}
	if !newInter.NotAfter.UTC().Truncate(time.Second).After(newInter.NotBefore.UTC().Truncate(time.Second)) {
		return BundleRecord{}, fmt.Errorf("%w: intermediate notAfter must be after notBefore", ErrInvalidInput)
	}
	if cur.Generation < 1 || cur.Generation+1 >= maxSafeInt {
		return BundleRecord{}, fmt.Errorf("%w: generation overflow", ErrInvalidInput)
	}
	var maxOrder int64 = -RootOrderStep
	for _, inter := range cur.ActiveIntermediates {
		if inter.ID == newInter.ID {
			return BundleRecord{}, fmt.Errorf("%w: intermediate %q already in bundle", ErrConflict, newInter.ID)
		}
		if inter.SPKISHA256 == newInter.SPKISHA256 {
			return BundleRecord{}, fmt.Errorf("%w: duplicate intermediate SPKI SHA-256", ErrConflict)
		}
		if inter.Order > maxOrder {
			maxOrder = inter.Order
		}
	}
	nextOrder := maxOrder + RootOrderStep
	if nextOrder >= maxSafeInt {
		return BundleRecord{}, fmt.Errorf("%w: intermediate order overflow", ErrInvalidInput)
	}
	entry := newInter
	entry.Order = nextOrder
	entry.State = StateVerifying

	inters := make([]BundleIntermediate, len(cur.ActiveIntermediates)+1)
	copy(inters, cur.ActiveIntermediates)
	inters[len(cur.ActiveIntermediates)] = entry
	slices.SortFunc(inters, func(a, b BundleIntermediate) int { return cmp.Compare(a.Order, b.Order) })

	return BundleRecord{
		TrustDomain:         cur.TrustDomain,
		Generation:          cur.Generation + 1,
		Roots:               slices.Clone(cur.Roots),
		ActiveIntermediates: inters,
	}, nil
}

// ApplyPromoteIntermediate computes the pure Phase 2 bundle transition promoting newID to active and oldID to retiring.
func ApplyPromoteIntermediate(cur BundleRecord, oldID, newID string) (BundleRecord, error) {
	if oldID == newID {
		return BundleRecord{}, fmt.Errorf("%w: old and new intermediate IDs must differ", ErrInvalidStateTransition)
	}
	if err := ValidateLabel(oldID); err != nil {
		return BundleRecord{}, err
	}
	if err := ValidateLabel(newID); err != nil {
		return BundleRecord{}, err
	}
	if cur.Generation < 1 || cur.Generation+1 >= maxSafeInt {
		return BundleRecord{}, fmt.Errorf("%w: generation overflow", ErrInvalidInput)
	}
	inters := slices.Clone(cur.ActiveIntermediates)
	oldIdx, newIdx := -1, -1
	for i, inter := range inters {
		switch inter.ID {
		case oldID:
			oldIdx = i
		case newID:
			newIdx = i
		}
	}
	if oldIdx < 0 || newIdx < 0 {
		return BundleRecord{}, fmt.Errorf("%w: old or new intermediate not found in bundle", ErrInvalidStateTransition)
	}
	if inters[oldIdx].State != StateActive {
		return BundleRecord{}, fmt.Errorf("%w: old intermediate %q state is %s, want active", ErrInvalidStateTransition, oldID, inters[oldIdx].State)
	}
	if inters[newIdx].State != StateVerifying {
		return BundleRecord{}, fmt.Errorf("%w: new intermediate %q state is %s, want verifying", ErrInvalidStateTransition, newID, inters[newIdx].State)
	}
	inters[oldIdx].State = StateRetiring
	inters[newIdx].State = StateActive
	return BundleRecord{
		TrustDomain:         cur.TrustDomain,
		Generation:          cur.Generation + 1,
		Roots:               slices.Clone(cur.Roots),
		ActiveIntermediates: inters,
	}, nil
}

// ApplyPruneIntermediate computes the pure Phase 4 bundle transition removing a retiring intermediate while keeping an active intermediate.
func ApplyPruneIntermediate(cur BundleRecord, oldID string) (BundleRecord, error) {
	if err := ValidateLabel(oldID); err != nil {
		return BundleRecord{}, err
	}
	if len(cur.ActiveIntermediates) <= 1 {
		return BundleRecord{}, ErrBundleLastIntermediate
	}
	if cur.Generation < 1 || cur.Generation+1 >= maxSafeInt {
		return BundleRecord{}, fmt.Errorf("%w: generation overflow", ErrInvalidInput)
	}
	inters := make([]BundleIntermediate, 0, len(cur.ActiveIntermediates)-1)
	found := false
	hasActive := false
	for _, inter := range cur.ActiveIntermediates {
		if inter.ID == oldID {
			if inter.State != StateRetiring {
				return BundleRecord{}, fmt.Errorf("%w: intermediate %q state is %s, want retiring", ErrInvalidStateTransition, oldID, inter.State)
			}
			found = true
			continue
		}
		if inter.State == StateActive {
			hasActive = true
		}
		inters = append(inters, inter)
	}
	if !found {
		return BundleRecord{}, fmt.Errorf("%w: intermediate %q not found in bundle", ErrInvalidStateTransition, oldID)
	}
	if !hasActive {
		return BundleRecord{}, fmt.Errorf("%w: pruning %q would leave no active intermediate", ErrInvalidStateTransition, oldID)
	}
	slices.SortFunc(inters, func(a, b BundleIntermediate) int { return cmp.Compare(a.Order, b.Order) })
	return BundleRecord{
		TrustDomain:         cur.TrustDomain,
		Generation:          cur.Generation + 1,
		Roots:               slices.Clone(cur.Roots),
		ActiveIntermediates: inters,
	}, nil
}

// PrepareRoot executes Phase 1 of Root CA rotation: appends newRoot as verifying to /sys/ca/bundle
// (incrementing generation) and stores /sys/ca/signers/<id> when newRoot.KeyPEM is non-empty.
func PrepareRoot(ctx context.Context, st SignerStore, newRoot SignerMaterial) (BundleRecord, store.Rev, error) {
	if err := checkSignerStore(st); err != nil {
		return BundleRecord{}, 0, err
	}
	sKey, err := SignerKey(newRoot.ID)
	if err != nil {
		return BundleRecord{}, 0, err
	}
	if err := requireEncryptedSignerKey(st, sKey); err != nil {
		return BundleRecord{}, 0, err
	}
	cur, ok, err := GetBundle(ctx, st)
	if err != nil {
		return BundleRecord{}, 0, err
	}
	if !ok {
		return BundleRecord{}, 0, ErrBundleNotFound
	}
	if err := validateCAProfile(newRoot.Cert, cur.TrustDomain, 1); err != nil {
		return BundleRecord{}, 0, fmt.Errorf("%w: %v", ErrInvalidIssuer, err)
	}
	entry, err := RootEntryFromMaterial(newRoot, 0, StateVerifying)
	if err != nil {
		return BundleRecord{}, 0, err
	}
	nextBundle, err := ApplyPrepareRoot(cur, entry)
	if err != nil {
		return BundleRecord{}, 0, err
	}
	bundleVal, err := EncodeBundle(nextBundle)
	if err != nil {
		return BundleRecord{}, 0, err
	}

	cmps := []store.Cmp{{Key: BundleKey, Op: store.CmpEqual, ModRev: cur.ModRev}}
	ops := []store.Op{{Type: store.OpPut, Key: BundleKey, Value: bundleVal}}

	if newRoot.KeyPEM != "" {
		sRec := newRoot.ToRecord(StateVerifying)
		sRec.Role = RoleRoot
		sVal, err := EncodeSigner(sRec)
		if err != nil {
			return BundleRecord{}, 0, err
		}
		cmps = append(cmps, store.Cmp{Key: sKey, Op: store.CmpEqual, ModRev: 0})
		ops = append(ops, store.Op{Type: store.OpPut, Key: sKey, Value: sVal})
	}

	committed, rev, err := st.Txn(ctx, cmps, ops)
	if err != nil {
		return BundleRecord{}, 0, err
	}
	if !committed {
		return BundleRecord{}, 0, ErrConflict
	}
	nextBundle.ModRev = rev
	return nextBundle, rev, nil
}

// PrepareIntermediate executes Phase 1 of Intermediate CA rotation by verifying newInter
// against an active or verifying root in /sys/ca/bundle, appending it as verifying to
// /sys/ca/bundle activeIntermediates (incrementing generation), and storing /sys/ca/signers/<id>.
func PrepareIntermediate(ctx context.Context, st SignerStore, td identity.TrustDomain, newInter SignerMaterial) (store.Rev, error) {
	if err := checkSignerStore(st); err != nil {
		return 0, err
	}
	sKey, err := SignerKey(newInter.ID)
	if err != nil {
		return 0, err
	}
	if err := requireEncryptedSignerKey(st, sKey); err != nil {
		return 0, err
	}
	if err := validateExpectedTD(td); err != nil {
		return 0, err
	}
	if err := validateCAProfile(newInter.Cert, td, 0); err != nil {
		return 0, fmt.Errorf("%w: %v", ErrInvalidIssuer, err)
	}
	bundle, ok, err := GetBundle(ctx, st)
	if err != nil {
		return 0, err
	}
	if !ok {
		return 0, ErrBundleNotFound
	}
	if bundle.TrustDomain.String() != td.String() {
		return 0, fmt.Errorf("%w: bundle trust domain %q does not match %q", ErrForeignTrustDomain, bundle.TrustDomain, td)
	}
	var matchedRootPEM string
	var matchedRootRaw []byte
	for _, r := range bundle.Roots {
		if r.State != StateActive && r.State != StateVerifying {
			continue
		}
		rootCert, pErr := ParseCertificatePEM([]byte(r.CertPEM))
		if pErr != nil {
			return 0, fmt.Errorf("%w: root %q: %v", ErrCorruptRecord, r.ID, pErr)
		}
		if err := validateCAProfile(rootCert, td, 1); err != nil {
			continue
		}
		if err := newInter.Cert.CheckSignatureFrom(rootCert); err == nil {
			matchedRootPEM = r.CertPEM
			matchedRootRaw = rootCert.Raw
			break
		}
	}
	if matchedRootPEM == "" {
		return 0, fmt.Errorf("%w: intermediate not signed by an active or verifying bundle root", ErrInvalidIssuer)
	}
	interEntry, err := IntermediateEntryFromMaterial(newInter, 0, StateVerifying)
	if err != nil {
		return 0, err
	}
	nextBundle, err := ApplyPrepareIntermediate(bundle, interEntry)
	if err != nil {
		return 0, err
	}
	bundleVal, err := EncodeBundle(nextBundle)
	if err != nil {
		return 0, err
	}
	sRec := newInter.ToRecord(StateVerifying)
	sRec.Role = RoleIntermediate
	if sRec.ChainPEM == "" {
		sRec.ChainPEM = matchedRootPEM
	} else {
		chainCert, err := ParseCertificatePEM([]byte(sRec.ChainPEM))
		if err != nil || !bytes.Equal(chainCert.Raw, matchedRootRaw) {
			return 0, fmt.Errorf("%w: intermediate chainPEM does not match signing bundle root", ErrInvalidIssuer)
		}
	}
	sVal, err := EncodeSigner(sRec)
	if err != nil {
		return 0, err
	}
	committed, rev, err := st.Txn(ctx,
		[]store.Cmp{
			{Key: BundleKey, Op: store.CmpEqual, ModRev: bundle.ModRev},
			{Key: sKey, Op: store.CmpEqual, ModRev: 0},
		},
		[]store.Op{
			{Type: store.OpPut, Key: BundleKey, Value: bundleVal},
			{Type: store.OpPut, Key: sKey, Value: sVal},
		},
	)
	if err != nil {
		return 0, err
	}
	if !committed {
		return 0, ErrConflict
	}
	return rev, nil
}

// PromoteSigner executes Phase 2 of CA rotation in a single CAS Txn: flips oldID (active -> retiring)
// and newID (verifying -> active) in /sys/ca/signers/* and /sys/ca/bundle (roots or activeIntermediates).
// Absent root signer keys (offline root mode) are guarded with ModRev == 0.
func PromoteSigner(ctx context.Context, st SignerStore, role SignerRole, oldID, newID string) (store.Rev, error) {
	if err := checkSignerStore(st); err != nil {
		return 0, err
	}
	if err := validateSignerRole(role); err != nil {
		return 0, err
	}
	if oldID == newID {
		return 0, fmt.Errorf("%w: old and new signer IDs must differ", ErrInvalidStateTransition)
	}
	oldKey, err := SignerKey(oldID)
	if err != nil {
		return 0, err
	}
	if err := requireEncryptedSignerKey(st, oldKey); err != nil {
		return 0, err
	}
	newKey, err := SignerKey(newID)
	if err != nil {
		return 0, err
	}
	if err := requireEncryptedSignerKey(st, newKey); err != nil {
		return 0, err
	}

	var cmps []store.Cmp
	var ops []store.Op

	oldRec, oldOK, err := GetSigner(ctx, st, oldID)
	if err != nil {
		return 0, err
	}
	if oldOK {
		if oldRec.Role != role {
			return 0, fmt.Errorf("%w: signer role mismatch", ErrInvalidStateTransition)
		}
		if oldRec.State != StateActive {
			return 0, fmt.Errorf("%w: old signer %q state is %s, want active", ErrInvalidStateTransition, oldID, oldRec.State)
		}
		nextOld := oldRec
		nextOld.State = StateRetiring
		oldVal, err := EncodeSigner(nextOld)
		if err != nil {
			return 0, err
		}
		cmps = append(cmps, store.Cmp{Key: oldKey, Op: store.CmpEqual, ModRev: oldRec.ModRev})
		ops = append(ops, store.Op{Type: store.OpPut, Key: oldKey, Value: oldVal})
	} else if role == RoleIntermediate {
		return 0, fmt.Errorf("%w: %s", ErrSignerNotFound, oldID)
	} else {
		cmps = append(cmps, store.Cmp{Key: oldKey, Op: store.CmpEqual, ModRev: 0})
	}

	newRec, newOK, err := GetSigner(ctx, st, newID)
	if err != nil {
		return 0, err
	}
	if newOK {
		if newRec.Role != role {
			return 0, fmt.Errorf("%w: signer role mismatch", ErrInvalidStateTransition)
		}
		if newRec.State != StateVerifying {
			return 0, fmt.Errorf("%w: new signer %q state is %s, want verifying", ErrInvalidStateTransition, newID, newRec.State)
		}
		nextNew := newRec
		nextNew.State = StateActive
		newVal, err := EncodeSigner(nextNew)
		if err != nil {
			return 0, err
		}
		cmps = append(cmps, store.Cmp{Key: newKey, Op: store.CmpEqual, ModRev: newRec.ModRev})
		ops = append(ops, store.Op{Type: store.OpPut, Key: newKey, Value: newVal})
	} else if role == RoleIntermediate {
		return 0, fmt.Errorf("%w: %s", ErrSignerNotFound, newID)
	} else {
		cmps = append(cmps, store.Cmp{Key: newKey, Op: store.CmpEqual, ModRev: 0})
	}

	curBundle, ok, err := GetBundle(ctx, st)
	if err != nil {
		return 0, err
	}
	if !ok {
		return 0, ErrBundleNotFound
	}
	var nextBundle BundleRecord
	if role == RoleRoot {
		nextBundle, err = ApplyPromoteRoot(curBundle, oldID, newID)
	} else {
		nextBundle, err = ApplyPromoteIntermediate(curBundle, oldID, newID)
	}
	if err != nil {
		return 0, err
	}
	bundleVal, err := EncodeBundle(nextBundle)
	if err != nil {
		return 0, err
	}
	cmps = append(cmps, store.Cmp{Key: BundleKey, Op: store.CmpEqual, ModRev: curBundle.ModRev})
	ops = append(ops, store.Op{Type: store.OpPut, Key: BundleKey, Value: bundleVal})

	committed, rev, err := st.Txn(ctx, cmps, ops)
	if err != nil {
		return 0, err
	}
	if !committed {
		return 0, ErrConflict
	}
	return rev, nil
}

// PruneRoot executes Phase 4 of Root CA rotation: removes retiring oldID from /sys/ca/bundle
// (incrementing generation) and deletes /sys/ca/signers/<oldID> atomically if present.
func PruneRoot(ctx context.Context, st SignerStore, oldID string) (BundleRecord, store.Rev, error) {
	if err := checkSignerStore(st); err != nil {
		return BundleRecord{}, 0, err
	}
	sKey, err := SignerKey(oldID)
	if err != nil {
		return BundleRecord{}, 0, err
	}
	if err := requireEncryptedSignerKey(st, sKey); err != nil {
		return BundleRecord{}, 0, err
	}
	cur, ok, err := GetBundle(ctx, st)
	if err != nil {
		return BundleRecord{}, 0, err
	}
	if !ok {
		return BundleRecord{}, 0, ErrBundleNotFound
	}
	nextBundle, err := ApplyPruneRoot(cur, oldID)
	if err != nil {
		return BundleRecord{}, 0, err
	}
	bundleVal, err := EncodeBundle(nextBundle)
	if err != nil {
		return BundleRecord{}, 0, err
	}

	cmps := []store.Cmp{{Key: BundleKey, Op: store.CmpEqual, ModRev: cur.ModRev}}
	ops := []store.Op{{Type: store.OpPut, Key: BundleKey, Value: bundleVal}}

	sRec, sOK, err := GetSigner(ctx, st, oldID)
	if err != nil {
		return BundleRecord{}, 0, err
	}
	if sOK {
		if sRec.Role != RoleRoot || sRec.State != StateRetiring {
			return BundleRecord{}, 0, fmt.Errorf("%w: signer %q is not a retiring root", ErrInvalidStateTransition, oldID)
		}
		cmps = append(cmps, store.Cmp{Key: sKey, Op: store.CmpEqual, ModRev: sRec.ModRev})
		ops = append(ops, store.Op{Type: store.OpDelete, Key: sKey})
	} else {
		cmps = append(cmps, store.Cmp{Key: sKey, Op: store.CmpEqual, ModRev: 0})
	}

	committed, rev, err := st.Txn(ctx, cmps, ops)
	if err != nil {
		return BundleRecord{}, 0, err
	}
	if !committed {
		return BundleRecord{}, 0, ErrConflict
	}
	nextBundle.ModRev = rev
	return nextBundle, rev, nil
}

// PruneIntermediate executes Phase 4 of Intermediate CA rotation: removes retiring oldID from
// /sys/ca/bundle activeIntermediates (incrementing generation) and deletes /sys/ca/signers/<oldID> atomically.
func PruneIntermediate(ctx context.Context, st SignerStore, oldID string) (store.Rev, error) {
	if err := checkSignerStore(st); err != nil {
		return 0, err
	}
	sKey, err := SignerKey(oldID)
	if err != nil {
		return 0, err
	}
	if err := requireEncryptedSignerKey(st, sKey); err != nil {
		return 0, err
	}
	cur, ok, err := GetBundle(ctx, st)
	if err != nil {
		return 0, err
	}
	if !ok {
		return 0, ErrBundleNotFound
	}
	nextBundle, err := ApplyPruneIntermediate(cur, oldID)
	if err != nil {
		return 0, err
	}
	bundleVal, err := EncodeBundle(nextBundle)
	if err != nil {
		return 0, err
	}
	sRec, ok, err := GetSigner(ctx, st, oldID)
	if err != nil {
		return 0, err
	}
	if !ok {
		return 0, fmt.Errorf("%w: %s", ErrSignerNotFound, oldID)
	}
	if sRec.Role != RoleIntermediate || sRec.State != StateRetiring {
		return 0, fmt.Errorf("%w: signer %q is not a retiring intermediate", ErrInvalidStateTransition, oldID)
	}
	committed, rev, err := st.Txn(ctx,
		[]store.Cmp{
			{Key: BundleKey, Op: store.CmpEqual, ModRev: cur.ModRev},
			{Key: sKey, Op: store.CmpEqual, ModRev: sRec.ModRev},
		},
		[]store.Op{
			{Type: store.OpPut, Key: BundleKey, Value: bundleVal},
			{Type: store.OpDelete, Key: sKey},
		},
	)
	if err != nil {
		return 0, err
	}
	if !committed {
		return 0, ErrConflict
	}
	return rev, nil
}

// IssueJoinToken reads /sys/ca/bundle, embeds every activeIntermediates SPKI SHA-256 into a new
// ntj2 join token, and stores its record with CAS checks on token absence and bundle ModRev.
func IssueJoinToken(ctx context.Context, st store.Store, boundNode, createdBy string, ttl time.Duration, replaceExisting bool, now time.Time, rng sim.Rand) (string, JoinTokenRecord, error) {
	if err := checkStore(st); err != nil {
		return "", JoinTokenRecord{}, err
	}
	bundle, ok, err := GetBundle(ctx, st)
	if err != nil {
		return "", JoinTokenRecord{}, err
	}
	if !ok {
		return "", JoinTokenRecord{}, ErrBundleNotFound
	}
	spkis, err := bundle.ActiveIntermediateSPKIs()
	if err != nil {
		return "", JoinTokenRecord{}, err
	}
	raw, rec, err := GenerateJoinToken(boundNode, createdBy, spkis, ttl, replaceExisting, now, rng)
	if err != nil {
		return "", JoinTokenRecord{}, err
	}
	rev, err := putJoinToken(ctx, st, rec, store.Cmp{Key: BundleKey, Op: store.CmpEqual, ModRev: bundle.ModRev})
	if err != nil {
		return "", JoinTokenRecord{}, err
	}
	rec.ModRev = rev
	return raw, rec, nil
}

// PutJoinToken creates /sys/join-tokens/<tokenID> with CAS absence check (ModRev == 0).
func PutJoinToken(ctx context.Context, st store.Store, rec JoinTokenRecord) (store.Rev, error) {
	return putJoinToken(ctx, st, rec)
}

func putJoinToken(ctx context.Context, st store.Store, rec JoinTokenRecord, extraCmps ...store.Cmp) (store.Rev, error) {
	if err := checkStore(st); err != nil {
		return 0, err
	}
	key, err := JoinTokenKey(rec.TokenID)
	if err != nil {
		return 0, err
	}
	if rec.Used {
		return 0, fmt.Errorf("%w: new join token must be unused", ErrInvalidInput)
	}
	val, err := EncodeJoinToken(rec)
	if err != nil {
		return 0, err
	}
	cmps := make([]store.Cmp, 0, 1+len(extraCmps))
	cmps = append(cmps, store.Cmp{Key: key, Op: store.CmpEqual, ModRev: 0})
	cmps = append(cmps, extraCmps...)
	ok, rev, err := st.Txn(ctx, cmps, []store.Op{{Type: store.OpPut, Key: key, Value: val}})
	if err != nil {
		return 0, err
	}
	if !ok {
		return 0, ErrConflict
	}
	return rev, nil
}

// GetJoinToken reads and decodes /sys/join-tokens/<tokenID>.
func GetJoinToken(ctx context.Context, st store.Store, tokenID string) (JoinTokenRecord, bool, error) {
	if err := checkStore(st); err != nil {
		return JoinTokenRecord{}, false, err
	}
	key, err := JoinTokenKey(tokenID)
	if err != nil {
		return JoinTokenRecord{}, false, err
	}
	kv, _, err := st.Get(ctx, key, 0)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return JoinTokenRecord{}, false, nil
		}
		return JoinTokenRecord{}, false, err
	}
	rec, err := DecodeJoinToken(tokenID, kv.Value, kv.ModRev)
	if err != nil {
		return JoinTokenRecord{}, false, err
	}
	return rec, true, nil
}

// ListJoinTokens reads a consistent snapshot of all /sys/join-tokens/* records.
func ListJoinTokens(ctx context.Context, st store.Store) ([]JoinTokenRecord, store.Rev, error) {
	if err := checkStore(st); err != nil {
		return nil, 0, err
	}
	var out []JoinTokenRecord
	var snapRev store.Rev
	cont := ""
	for {
		kvs, rev, next, err := st.Range(ctx, JoinTokenKeyPrefix, snapRev, listPageSize, cont)
		if err != nil {
			return nil, 0, err
		}
		if snapRev == 0 {
			snapRev = rev
		}
		for _, kv := range kvs {
			tokenID, ok := strings.CutPrefix(kv.Key, JoinTokenKeyPrefix)
			if !ok {
				return nil, 0, fmt.Errorf("%w: unexpected join token key", ErrCorruptRecord)
			}
			rec, err := DecodeJoinToken(tokenID, kv.Value, kv.ModRev)
			if err != nil {
				return nil, 0, err
			}
			out = append(out, rec)
		}
		if next == "" {
			return out, snapRev, nil
		}
		cont = next
	}
}

// DeleteJoinToken removes /sys/join-tokens/<tokenID> using CAS if present.
func DeleteJoinToken(ctx context.Context, st store.Store, tokenID string) error {
	if err := checkStore(st); err != nil {
		return err
	}
	key, err := JoinTokenKey(tokenID)
	if err != nil {
		return err
	}
	for {
		kv, _, err := st.Get(ctx, key, 0)
		if err != nil {
			if errors.Is(err, store.ErrNotFound) {
				return nil
			}
			return err
		}
		ok, _, err := st.Txn(ctx,
			[]store.Cmp{{Key: key, Op: store.CmpEqual, ModRev: kv.ModRev}},
			[]store.Op{{Type: store.OpDelete, Key: key}},
		)
		if err != nil {
			return err
		}
		if ok {
			return nil
		}
	}
}

// GCJoinTokens deletes /sys/join-tokens/* records with now >= expiresAt + JoinTokenGCGrace
// using a single ModRev-checked delete per record, skipping records modified concurrently.
func GCJoinTokens(ctx context.Context, st store.Store, now time.Time) (int, error) {
	if err := checkStore(st); err != nil {
		return 0, err
	}
	if err := validateTimestamp(now); err != nil {
		return 0, err
	}
	recs, _, err := ListJoinTokens(ctx, st)
	if err != nil {
		return 0, err
	}
	nowUTC := now.UTC()
	deleted := 0
	for _, rec := range recs {
		if nowUTC.Before(rec.ExpiresAt.Add(JoinTokenGCGrace)) {
			continue
		}
		key, err := JoinTokenKey(rec.TokenID)
		if err != nil {
			return deleted, err
		}
		ok, _, err := st.Txn(ctx,
			[]store.Cmp{{Key: key, Op: store.CmpEqual, ModRev: rec.ModRev}},
			[]store.Op{{Type: store.OpDelete, Key: key}},
		)
		if err != nil {
			return deleted, err
		}
		if ok {
			deleted++
		}
	}
	return deleted, nil
}

// ConsumeJoinToken verifies rawToken in constant time against /sys/join-tokens/<tokenId>,
// checks boundNode, unused status, and now < expiresAt, and atomically marks it consumed via CAS.
// When replaceExisting is false, it also guards that /sys/nodes/<boundNode> is absent without consuming the token.
func ConsumeJoinToken(ctx context.Context, st store.Store, rawToken, boundNode, serialHex string, now time.Time) (JoinTokenRecord, error) {
	if err := checkStore(st); err != nil {
		return JoinTokenRecord{}, err
	}
	tokenID, spkis, secret, err := ParseJoinToken(rawToken)
	if err != nil {
		return JoinTokenRecord{}, ErrInvalidJoinToken
	}
	if err := ValidateLabel(boundNode); err != nil {
		return JoinTokenRecord{}, fmt.Errorf("%w: invalid boundNode", ErrInvalidInput)
	}
	if serialHex != "" && !isLowerHexLen(serialHex, 1, 64) {
		return JoinTokenRecord{}, fmt.Errorf("%w: invalid serialHex", ErrInvalidInput)
	}
	if err := validateTimestamp(now); err != nil {
		return JoinTokenRecord{}, err
	}
	key, err := JoinTokenKey(tokenID)
	if err != nil {
		return JoinTokenRecord{}, ErrInvalidJoinToken
	}
	kv, _, err := st.Get(ctx, key, 0)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return JoinTokenRecord{}, ErrInvalidJoinToken
		}
		return JoinTokenRecord{}, err
	}
	rec, err := DecodeJoinToken(tokenID, kv.Value, kv.ModRev)
	if err != nil {
		return JoinTokenRecord{}, err
	}
	// Verify the SPKI set and secret in constant time before exposing metadata checks.
	if !VerifyJoinTokenSecret(rec, spkis, secret) {
		return JoinTokenRecord{}, ErrInvalidJoinToken
	}
	// Every pinned intermediate must still be active; reject without consuming otherwise.
	bundle, ok, err := GetBundle(ctx, st)
	if err != nil {
		return JoinTokenRecord{}, err
	}
	if !ok {
		return JoinTokenRecord{}, ErrInvalidJoinToken
	}
	active, err := bundle.ActiveIntermediateSPKIs()
	if err != nil {
		return JoinTokenRecord{}, err
	}
	for _, p := range spkis {
		if !slices.Contains(active, p) {
			return JoinTokenRecord{}, ErrInvalidJoinToken
		}
	}
	if rec.BoundNode != boundNode {
		return JoinTokenRecord{}, ErrJoinTokenNodeMismatch
	}
	if rec.Used {
		return JoinTokenRecord{}, ErrJoinTokenUsed
	}
	if !now.UTC().Before(rec.ExpiresAt) {
		return JoinTokenRecord{}, ErrJoinTokenExpired
	}

	next := rec
	next.Used = true
	next.ConsumedAt = now.UTC().Truncate(time.Second)
	next.ConsumedSerialHex = serialHex
	val, err := EncodeJoinToken(next)
	if err != nil {
		return JoinTokenRecord{}, err
	}

	cmps := []store.Cmp{
		{Key: key, Op: store.CmpEqual, ModRev: kv.ModRev},
		{Key: BundleKey, Op: store.CmpEqual, ModRev: bundle.ModRev},
	}
	var nKey string
	if !rec.ReplaceExisting {
		nKey, err = nodeRegistryKey(boundNode)
		if err != nil {
			return JoinTokenRecord{}, err
		}
		cmps = append(cmps, store.Cmp{Key: nKey, Op: store.CmpEqual, ModRev: 0})
	}
	ok, rev, err := st.Txn(ctx, cmps, []store.Op{{Type: store.OpPut, Key: key, Value: val}})
	if err != nil {
		return JoinTokenRecord{}, err
	}
	if !ok {
		// Check token status before node existence so concurrent replay returns ErrJoinTokenUsed.
		latest, exists, gErr := GetJoinToken(ctx, st, tokenID)
		if gErr != nil {
			return JoinTokenRecord{}, gErr
		}
		if !exists {
			return JoinTokenRecord{}, ErrInvalidJoinToken
		}
		if latest.Used {
			return JoinTokenRecord{}, ErrJoinTokenUsed
		}
		if nKey != "" {
			if _, _, nErr := st.Get(ctx, nKey, 0); nErr == nil {
				return JoinTokenRecord{}, ErrNodeAlreadyExists
			} else if !errors.Is(nErr, store.ErrNotFound) {
				return JoinTokenRecord{}, nErr
			}
		}
		return JoinTokenRecord{}, ErrConflict
	}
	next.ModRev = rev
	return next, nil
}

// PutCSR creates /sys/csr/<id> with CAS absence check (ModRev == 0).
func PutCSR(ctx context.Context, st store.Store, rec CSRRecord) (store.Rev, error) {
	if err := checkStore(st); err != nil {
		return 0, err
	}
	key, err := CSRKey(rec.ID)
	if err != nil {
		return 0, err
	}
	val, err := EncodeCSR(rec)
	if err != nil {
		return 0, err
	}
	ok, rev, err := st.Txn(ctx,
		[]store.Cmp{{Key: key, Op: store.CmpEqual, ModRev: 0}},
		[]store.Op{{Type: store.OpPut, Key: key, Value: val}},
	)
	if err != nil {
		return 0, err
	}
	if !ok {
		return 0, ErrConflict
	}
	return rev, nil
}

// GetCSR reads and decodes /sys/csr/<id>.
func GetCSR(ctx context.Context, st store.Store, id string) (CSRRecord, bool, error) {
	if err := checkStore(st); err != nil {
		return CSRRecord{}, false, err
	}
	key, err := CSRKey(id)
	if err != nil {
		return CSRRecord{}, false, err
	}
	kv, _, err := st.Get(ctx, key, 0)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return CSRRecord{}, false, nil
		}
		return CSRRecord{}, false, err
	}
	rec, err := DecodeCSR(id, kv.Value, kv.ModRev)
	if err != nil {
		return CSRRecord{}, false, err
	}
	return rec, true, nil
}

func validCSRTransition(from, to CSRState) bool {
	switch from {
	case CSRPending:
		return to == CSRApproved || to == CSRIssued || to == CSRDenied || to == CSRExpired
	case CSRApproved:
		return to == CSRIssued || to == CSRDenied || to == CSRExpired
	default:
		return false
	}
}

// TransitionCSR atomically updates /sys/csr/<id> from cur.State to next.State gated by cur.ModRev.
func TransitionCSR(ctx context.Context, st store.Store, cur, next CSRRecord) (store.Rev, error) {
	if err := checkStore(st); err != nil {
		return 0, err
	}
	if cur.ID != next.ID {
		return 0, fmt.Errorf("%w: CSR ID mismatch", ErrInvalidInput)
	}
	if cur.ModRev <= 0 {
		return 0, fmt.Errorf("%w: expected positive ModRev", ErrInvalidInput)
	}
	if !validCSRTransition(cur.State, next.State) {
		return 0, fmt.Errorf("%w: cannot transition CSR from %s to %s", ErrInvalidStateTransition, cur.State, next.State)
	}
	if cur.Requester != next.Requester ||
		cur.RequestedSpiffeID != next.RequestedSpiffeID ||
		cur.CSRPEM != next.CSRPEM ||
		cur.TTLSeconds != next.TTLSeconds ||
		!cur.CreatedAt.UTC().Truncate(time.Second).Equal(next.CreatedAt.UTC().Truncate(time.Second)) ||
		!cur.ExpiresAt.UTC().Truncate(time.Second).Equal(next.ExpiresAt.UTC().Truncate(time.Second)) {
		return 0, fmt.Errorf("%w: immutable CSR submission fields cannot be modified", ErrInvalidInput)
	}
	key, err := CSRKey(cur.ID)
	if err != nil {
		return 0, err
	}
	val, err := EncodeCSR(next)
	if err != nil {
		return 0, err
	}
	ok, rev, err := st.Txn(ctx,
		[]store.Cmp{{Key: key, Op: store.CmpEqual, ModRev: cur.ModRev}},
		[]store.Op{{Type: store.OpPut, Key: key, Value: val}},
	)
	if err != nil {
		return 0, err
	}
	if !ok {
		return 0, ErrConflict
	}
	return rev, nil
}
