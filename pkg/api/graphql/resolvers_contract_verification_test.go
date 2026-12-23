package graphql

import (
	"context"
	"encoding/json"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/0xmhha/indexer-go/internal/verification"
	"github.com/0xmhha/indexer-go/internal/verifier"
	"github.com/0xmhha/indexer-go/pkg/core/port"
	"github.com/ethereum/go-ethereum/common"
	"github.com/graphql-go/graphql"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
)

const verifiedTestAddress = "0x1234567890abcdef1234567890abcdef12345678"

// verifyStorage records contract verifications on top of the shared mock.
type verifyStorage struct {
	*mockStorage
	mu       sync.Mutex
	verified map[common.Address]*port.ContractVerification
}

func (v *verifyStorage) IsContractVerified(_ context.Context, a common.Address) (bool, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	rec, ok := v.verified[a]
	return ok && rec.IsVerified, nil
}

func (v *verifyStorage) SetContractVerification(_ context.Context, rec *port.ContractVerification) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.verified[rec.Address] = rec
	return nil
}

// countingVerifier succeeds and counts Verify calls; onVerify runs inside it.
type countingVerifier struct {
	calls    atomic.Int32
	onVerify func()
	// immutables is what Verify reports of the deployed code.
	immutables []port.ImmutableValue
}

func (c *countingVerifier) Verify(context.Context, *verifier.VerificationRequest) (*verifier.VerificationResult, error) {
	c.calls.Add(1)
	if c.onVerify != nil {
		c.onVerify()
	}
	return &verifier.VerificationResult{Success: true, ABI: "[]", MatchGrade: port.MatchGradeExact, EVMVersion: "cancun", Immutables: c.immutables}, nil
}
func (c *countingVerifier) GetDeployedBytecode(context.Context, common.Address) (string, error) {
	return "", nil
}
func (c *countingVerifier) CompareBytecode(_, _, _ string) (bool, error) { return false, nil }
func (c *countingVerifier) Close() error                                 { return nil }

func newVerifySchema(t *testing.T, store *verifyStorage, v verifier.Verifier) *Schema {
	t.Helper()
	s, err := NewSchema(store, zap.NewNop())
	require.NoError(t, err)
	s.verification = verification.New(store, v, verification.Options{})
	return s
}

func verifyParams() graphql.ResolveParams {
	return graphql.ResolveParams{
		Context: context.Background(),
		Args: map[string]interface{}{
			"address":         verifiedTestAddress,
			"sourceCode":      "contract Foo {}",
			"compilerVersion": "v0.8.0",
		},
	}
}

func newVerifyStorage() *verifyStorage {
	return &verifyStorage{mockStorage: &mockStorage{}, verified: map[common.Address]*port.ContractVerification{}}
}

func TestVerifyContractRefusesVerifiedContract(t *testing.T) {
	store := newVerifyStorage()
	original := &port.ContractVerification{Address: common.HexToAddress(verifiedTestAddress), IsVerified: true, Name: "Original"}
	store.verified[original.Address] = original
	cv := &countingVerifier{}
	s := newVerifySchema(t, store, cv)

	_, err := s.resolveVerifyContract(verifyParams())

	require.Error(t, err)
	assert.Contains(t, err.Error(), "already verified")
	assert.Zero(t, cv.calls.Load(), "a verified contract is not compiled again")
	assert.Same(t, original, store.verified[original.Address])
}

func TestVerifyContractRechecksBeforeStoring(t *testing.T) {
	store := newVerifyStorage()
	other := &port.ContractVerification{Address: common.HexToAddress(verifiedTestAddress), IsVerified: true, Name: "Other"}
	cv := &countingVerifier{onVerify: func() {
		store.mu.Lock()
		store.verified[other.Address] = other
		store.mu.Unlock()
	}}
	s := newVerifySchema(t, store, cv)

	_, err := s.resolveVerifyContract(verifyParams())

	require.Error(t, err)
	assert.Contains(t, err.Error(), "already verified")
	assert.Same(t, other, store.verified[other.Address], "the earlier record is not overwritten")
}

func TestVerifyContractStoresUnverifiedContract(t *testing.T) {
	store := newVerifyStorage()
	s := newVerifySchema(t, store, &countingVerifier{})

	_, err := s.resolveVerifyContract(verifyParams())

	require.NoError(t, err)
	assert.Contains(t, store.verified, common.HexToAddress(verifiedTestAddress))
}

func (v *verifyStorage) GetContractVerification(_ context.Context, a common.Address) (*port.ContractVerification, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if rec, ok := v.verified[a]; ok {
		return rec, nil
	}
	return nil, port.ErrNotFound
}

// queryMatchGrade runs query and returns the matchGrade of the object at path.
func queryMatchGrade(t *testing.T, s *Schema, query string, path ...string) interface{} {
	t.Helper()
	res := graphql.Do(graphql.Params{Schema: s.Schema(), RequestString: query, Context: context.Background()})
	require.Empty(t, res.Errors)
	value := res.Data
	for _, key := range append(path, "matchGrade") {
		object, ok := value.(map[string]interface{})
		require.True(t, ok, "no object at %q in %v", key, res.Data)
		require.Contains(t, object, key)
		value = object[key]
	}
	return value
}

func TestContractVerificationMatchGrade(t *testing.T) {
	const (
		verify = `mutation { verifyContract(address: "` + verifiedTestAddress + `", sourceCode: "contract Foo {}", ` +
			`compilerVersion: "v0.8.0", optimizationEnabled: false) { matchGrade } }`
		single   = `{ contractVerification(address: "` + verifiedTestAddress + `") { matchGrade } }`
		overview = `{ addressOverview(address: "` + verifiedTestAddress + `") { verificationInfo { matchGrade } } }`
	)

	t.Run("verified now", func(t *testing.T) {
		store := newVerifyStorage()
		s := newVerifySchema(t, store, &countingVerifier{})

		assert.Equal(t, "exact", queryMatchGrade(t, s, verify, "verifyContract"))
		assert.Equal(t, "exact", queryMatchGrade(t, s, single, "contractVerification"))
		assert.Equal(t, "exact", queryMatchGrade(t, s, overview, "addressOverview", "verificationInfo"))
		stored := store.verified[common.HexToAddress(verifiedTestAddress)]
		assert.Equal(t, port.MatchGradeExact, stored.MatchGrade)
		assert.Equal(t, "cancun", stored.EVMVersion)
	})

	t.Run("record without a grade", func(t *testing.T) {
		store := newVerifyStorage()
		address := common.HexToAddress(verifiedTestAddress)
		store.verified[address] = &port.ContractVerification{Address: address, IsVerified: true}
		s := newVerifySchema(t, store, &countingVerifier{})

		assert.Equal(t, "unknown", queryMatchGrade(t, s, single, "contractVerification"))
		assert.Equal(t, "unknown", queryMatchGrade(t, s, overview, "addressOverview", "verificationInfo"))
	})

	t.Run("record that does not verify", func(t *testing.T) {
		store := newVerifyStorage()
		address := common.HexToAddress(verifiedTestAddress)
		store.verified[address] = &port.ContractVerification{Address: address, MatchGrade: port.MatchGradeExact}
		s := newVerifySchema(t, store, &countingVerifier{})

		assert.Nil(t, queryMatchGrade(t, s, single, "contractVerification"))
		assert.Nil(t, queryMatchGrade(t, s, overview, "addressOverview", "verificationInfo"))
	})

	t.Run("not verified", func(t *testing.T) {
		s := newVerifySchema(t, newVerifyStorage(), &countingVerifier{})

		assert.Nil(t, queryMatchGrade(t, s, single, "contractVerification"))
	})
}

func TestContractVerificationImmutables(t *testing.T) {
	const (
		fields = `{ immutables { id value positions { start length } } }`
		verify = `mutation { verifyContract(address: "` + verifiedTestAddress + `", sourceCode: "contract Foo {}", ` +
			`compilerVersion: "v0.8.0", optimizationEnabled: false) ` + fields + ` }`
		single   = `{ contractVerification(address: "` + verifiedTestAddress + `") ` + fields + ` }`
		overview = `{ addressOverview(address: "` + verifiedTestAddress + `") { verificationInfo { immutables { id } } } }`
	)
	query := func(t *testing.T, s *Schema, request string) string {
		t.Helper()
		res := graphql.Do(graphql.Params{Schema: s.Schema(), RequestString: request, Context: context.Background()})
		require.Empty(t, res.Errors)
		data, err := json.Marshal(res.Data)
		require.NoError(t, err)
		return string(data)
	}
	const stored = `{"immutables":[{"id":"3","value":"0x0064","positions":[{"start":1,"length":2},{"start":9,"length":2}]}]}`

	t.Run("verified now", func(t *testing.T) {
		store := newVerifyStorage()
		s := newVerifySchema(t, store, &countingVerifier{immutables: []port.ImmutableValue{
			{ID: "3", Value: "0x0064", Positions: []port.ImmutablePosition{{Start: 1, Length: 2}, {Start: 9, Length: 2}}},
		}})

		assert.JSONEq(t, `{"verifyContract":`+stored+`}`, query(t, s, verify))
		assert.JSONEq(t, `{"contractVerification":`+stored+`}`, query(t, s, single))
		// The address overview builds its own record and leaves the field out.
		assert.JSONEq(t, `{"addressOverview":{"verificationInfo":{"immutables":null}}}`, query(t, s, overview))
	})

	for name, tt := range map[string]struct {
		immutables []port.ImmutableValue
		want       string
	}{
		"record without values": {nil, `null`},
		"no immutables":         {[]port.ImmutableValue{}, `[]`},
	} {
		t.Run(name, func(t *testing.T) {
			store := newVerifyStorage()
			address := common.HexToAddress(verifiedTestAddress)
			store.verified[address] = &port.ContractVerification{Address: address, IsVerified: true, Immutables: tt.immutables}
			s := newVerifySchema(t, store, &countingVerifier{})

			assert.JSONEq(t, `{"contractVerification":{"immutables":`+tt.want+`}}`, query(t, s, single))
		})
	}
}
