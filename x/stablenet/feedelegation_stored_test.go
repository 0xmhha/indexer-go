package stablenet_test

import (
	"bytes"
	"encoding/hex"
	"math/big"
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/ethereum/go-ethereum/rlp"
	"github.com/stretchr/testify/require"

	"github.com/0xmhha/indexer-go/pkg/core/model"
	"github.com/0xmhha/indexer-go/x/stablenet"
)

// storedFeeDelegationRecord mirrors the stored form of a fee delegation
// extension. Fields may only be appended; the golden below pins it.
type storedFeeDelegationRecord struct {
	FeePayer   common.Address
	V, R, S    *big.Int
	SenderHash common.Hash
	Invalid    bool `rlp:"optional"`
}

// storedExtensionName is the name written with the stored extension. Renaming
// it needs a data migration.
const storedExtensionName = "stablenet.fee_delegation"

func fixedKey(t *testing.T, hexKey string) *ecdsaKey {
	t.Helper()
	k, err := crypto.HexToECDSA(hexKey)
	require.NoError(t, err)
	return &ecdsaKey{key: k, addr: crypto.PubkeyToAddress(k.PublicKey)}
}

// TestFeeDelegationStoredForm pins the bytes a fee delegation extension has
// in storage: the extension name and the RLP record.
func TestFeeDelegationStoredForm(t *testing.T) {
	sender := fixedKey(t, "1111111111111111111111111111111111111111111111111111111111111111")
	payer := fixedKey(t, "2222222222222222222222222222222222222222222222222222222222222222")
	to := common.HexToAddress("0x00000000000000000000000000000000000ABCDE")

	tx, err := stablenet.DecodeFeeDelegationTx(synthFeeDelegationJSON(t, sender, payer, payer.addr, &to))
	require.NoError(t, err)
	fd, ok := stablenet.FeeDelegationOf(tx)
	require.True(t, ok)

	want, err := rlp.EncodeToBytes(&storedFeeDelegationRecord{fd.FeePayer, fd.V, fd.R, fd.S, fd.SenderHash, fd.Invalid})
	require.NoError(t, err)
	require.Equal(t, goldenFeeDelegationRecord, hex.EncodeToString(want), "stored record layout")

	enc, err := model.EncodeTransaction(tx)
	require.NoError(t, err)
	require.True(t, bytes.Contains(enc, []byte(storedExtensionName)), "extension name is stored")
	require.True(t, bytes.Contains(enc, want), "record bytes are stored")

	got, err := model.DecodeTransaction(enc)
	require.NoError(t, err)
	gotFD, ok := stablenet.FeeDelegationOf(got)
	require.True(t, ok)
	require.Equal(t, fd.FeePayer, gotFD.FeePayer)
	require.Equal(t, 0, fd.V.Cmp(gotFD.V))
	require.Equal(t, 0, fd.R.Cmp(gotFD.R))
	require.Equal(t, 0, fd.S.Cmp(gotFD.S))
	require.Equal(t, fd.SenderHash, gotFD.SenderHash)
	require.Equal(t, fd.Invalid, gotFD.Invalid)
}

// TestFeeDelegationStoredFormInvalidFlag pins that the Invalid flag is the
// last, optional field: a record without it decodes as valid.
func TestFeeDelegationStoredFormInvalidFlag(t *testing.T) {
	type legacyRecord struct {
		FeePayer   common.Address
		V, R, S    *big.Int
		SenderHash common.Hash
	}
	payer := common.Address{0x01}
	legacy, err := rlp.EncodeToBytes(&legacyRecord{payer, big.NewInt(1), big.NewInt(2), big.NewInt(3), common.Hash{0x09}})
	require.NoError(t, err)
	var rec storedFeeDelegationRecord
	require.NoError(t, rlp.DecodeBytes(legacy, &rec))
	require.False(t, rec.Invalid)
}

// goldenFeeDelegationRecord is the record of the fixed-key transaction above.
const goldenFeeDelegationRecord = "f879941563915e194d8cfba1943570603f7606a311550880a07b2b3ee80ba55394073e2dfb7fa2c309e51411d7c1784da1c96a283f790d113ba015eb66498d619c163391093c3d4c641b2c5b5b73d878c2a5245983b2d73a338ba0864cd6881c0c998f36e61ef08c0658d1472892d8af99071b599c969977c14c28"
