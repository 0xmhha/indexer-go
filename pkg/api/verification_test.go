package api

import (
	"context"
	"encoding/json"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"runtime/pprof"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ethereum/go-ethereum/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/0xmhha/indexer-go/internal/verification"
	"github.com/0xmhha/indexer-go/internal/verifier"
	"github.com/0xmhha/indexer-go/pkg/core/port"
)

const (
	vfSource = "contract Foo {}"
	// vfShort is a server timeout the slow verifications outlast.
	vfShort = 200 * time.Millisecond
	vfSlow  = 3 * vfShort
)

// vfMutation verifies address through GraphQL with the inputs vfForm sends.
func vfMutation(address string) string {
	return `mutation { verifyContract(address: "` + address + `", sourceCode: "` + vfSource + `", ` +
		`compilerVersion: "v0.8.20", contractName: "a.sol:Foo", optimizationEnabled: true, ` +
		`constructorArguments: "01", licenseType: "MIT") { name compilerVersion matchGrade } }`
}

// vfForm verifies address through the Etherscan API.
func vfForm(address string) string {
	return url.Values{"module": {"contract"}, "action": {"verifysourcecode"}, "contractaddress": {address},
		"sourceCode": {vfSource}, "compilerversion": {"v0.8.20"}, "contractname": {"a.sol:Foo"},
		"optimizationUsed": {"1"}, "constructorArguments": {"01"}, "licenseType": {"MIT"}}.Encode()
}

// vfStore keeps verification records.
type vfStore struct {
	asmStore
	mu      sync.Mutex
	records map[common.Address]*port.ContractVerification
}

func (s *vfStore) IsContractVerified(_ context.Context, a common.Address) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.records[a] != nil, nil
}

func (s *vfStore) SetContractVerification(_ context.Context, r *port.ContractVerification) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.records == nil {
		s.records = map[common.Address]*port.ContractVerification{}
	}
	s.records[r.Address] = r
	return nil
}

func (s *vfStore) record(address string) *port.ContractVerification {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.records[common.HexToAddress(address)]
}

// vfVerifier succeeds once gate is closed, unless its context ends first.
type vfVerifier struct {
	verifier.Verifier
	gate    chan struct{}
	calls   atomic.Int32
	entered chan struct{}
	ended   chan struct{} // one value per call whose context ended
}

func newVFVerifier() *vfVerifier {
	return &vfVerifier{gate: make(chan struct{}), entered: make(chan struct{}, 8), ended: make(chan struct{}, 8)}
}

// openVFVerifier answers at once.
func openVFVerifier() *vfVerifier {
	v := newVFVerifier()
	close(v.gate)
	return v
}

func (v *vfVerifier) Verify(ctx context.Context, _ *verifier.VerificationRequest) (*verifier.VerificationResult, error) {
	v.calls.Add(1)
	select {
	case v.entered <- struct{}{}:
	default:
	}
	select {
	case <-v.gate:
		return &verifier.VerificationResult{Success: true, ABI: "[]", MatchGrade: port.MatchGradeExact}, nil
	case <-ctx.Done():
		select {
		case v.ended <- struct{}{}:
		default:
		}
		return nil, ctx.Err()
	}
}

func vfServer(t *testing.T, v verifier.Verifier, store *vfStore, limit time.Duration, mutate ...func(*Config)) *Server {
	t.Helper()
	return asmServer(t, asmConfig(mutate...), store, &ServerOptions{Verifier: v, VerificationTimeout: limit})
}

// vfListen serves s with its own http.Server, so that its timeouts apply.
func vfListen(t *testing.T, s *Server) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = s.server.Serve(ln)
	}()
	t.Cleanup(func() {
		_ = s.server.Close()
		<-done
	})
	return "http://" + ln.Addr().String()
}

// vfPost sends one GraphQL document over the network and returns the body.
func vfPost(ctx context.Context, base, query string) (string, error) {
	body, err := json.Marshal(map[string]string{"query": query})
	if err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/graphql", strings.NewReader(string(body)))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	client := &http.Client{Transport: &http.Transport{DisableKeepAlives: true}}
	res, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer func() { _ = res.Body.Close() }()
	data, err := io.ReadAll(res.Body)
	return string(data), err
}

func vfSubmit(s *Server, address string) *httptest.ResponseRecorder {
	return asmDo(s, http.MethodPost, "/api", vfForm(address), "Content-Type", "application/x-www-form-urlencoded")
}

// vfCode is the extensions.code of the response's first error, "" without one.
func vfCode(t *testing.T, body string) string {
	t.Helper()
	var res struct {
		Errors []struct {
			Extensions struct {
				Code string `json:"code"`
			} `json:"extensions"`
		} `json:"errors"`
	}
	require.NoError(t, json.Unmarshal([]byte(body), &res), body)
	if len(res.Errors) == 0 {
		return ""
	}
	return res.Errors[0].Extensions.Code
}

func vfWait(t *testing.T, ch <-chan struct{}, what string) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(asmWait):
		t.Fatalf("timed out waiting for %s", what)
	}
}

func TestVerificationBothPathsStoreTheSameRecord(t *testing.T) {
	viaGraphQL, viaEtherscan := &vfStore{}, &vfStore{}
	g := vfServer(t, openVFVerifier(), viaGraphQL, 0)
	e := vfServer(t, openVFVerifier(), viaEtherscan, 0)

	body := asmGraphQL(g, "/graphql", vfMutation(asmAddress))
	require.NotContains(t, body, "errors")
	assert.Contains(t, body, `"name":"Foo"`)
	require.Contains(t, vfSubmit(e, asmAddress).Body.String(), `"status":"1"`)
	require.Eventually(t, func() bool { return viaEtherscan.record(asmAddress) != nil }, asmWait, time.Millisecond)

	want, got := *viaEtherscan.record(asmAddress), *viaGraphQL.record(asmAddress)
	want.VerifiedAt, got.VerifiedAt = time.Time{}, time.Time{}
	assert.Equal(t, want, got)
	assert.Equal(t, "0.8.20", got.CompilerVersion)
	assert.Equal(t, "Foo", got.Name)
}

func TestVerificationPendingAddressIsSharedByBothPaths(t *testing.T) {
	v := newVFVerifier()
	s := vfServer(t, v, &vfStore{}, 0)

	require.Contains(t, vfSubmit(s, asmAddress).Body.String(), `"status":"1"`)
	vfWait(t, v.entered, "the verification to start")
	body := asmGraphQL(s, "/graphql", vfMutation(asmAddress))

	assert.Equal(t, "ALREADY_PENDING", vfCode(t, body), body)
	assert.Contains(t, body, verification.ErrAlreadyPending.Error())
	close(v.gate)
	assert.EqualValues(t, 1, v.calls.Load())
}

func TestVerificationConcurrentPathsCompileOnce(t *testing.T) {
	v := newVFVerifier()
	s := vfServer(t, v, &vfStore{}, 0)
	start := make(chan struct{})
	refused := make(chan struct{}, 2)
	var etherscan, mutation string
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		<-start
		rec := vfSubmit(s, asmAddress)
		etherscan = rec.Body.String()
		if rec.Code == http.StatusConflict {
			refused <- struct{}{}
		}
	}()
	go func() {
		defer wg.Done()
		<-start
		mutation = asmGraphQL(s, "/graphql", vfMutation(asmAddress))
		if strings.Contains(mutation, "ALREADY_PENDING") {
			refused <- struct{}{}
		}
	}()

	close(start)
	vfWait(t, refused, "one path to be refused")
	close(v.gate)
	wg.Wait()

	won := strings.Contains(etherscan, `"status":"1"`)
	assert.NotEqual(t, won, !strings.Contains(mutation, "errors"), "%s %s", etherscan, mutation)
	require.Eventually(t, func() bool { return v.calls.Load() == 1 }, asmWait, time.Millisecond)
}

func TestVerificationRefusesVerifiedOnBothPaths(t *testing.T) {
	v := openVFVerifier()
	original := &port.ContractVerification{Address: common.HexToAddress(asmAddress), IsVerified: true, Name: "Original"}
	store := &vfStore{records: map[common.Address]*port.ContractVerification{original.Address: original}}
	s := vfServer(t, v, store, 0)

	body := asmGraphQL(s, "/graphql", vfMutation(asmAddress))
	assert.Equal(t, "ALREADY_VERIFIED", vfCode(t, body), body)
	assert.Contains(t, body, "contract source code already verified")
	assert.Contains(t, vfSubmit(s, asmAddress).Body.String(), "Contract source code already verified")
	assert.Zero(t, v.calls.Load())
	assert.Same(t, original, store.record(asmAddress))
}

func TestVerificationPendingBoundIsSharedByBothPaths(t *testing.T) {
	v := newVFVerifier()
	s := vfServer(t, v, &vfStore{}, 0)
	address := func(i int) string { return common.BigToAddress(big.NewInt(int64(i))).Hex() }
	mutation := make(chan string, 1)
	go func() { mutation <- asmGraphQL(s, "/graphql", vfMutation(address(1))) }()
	vfWait(t, v.entered, "the mutation to compile")

	for i := 2; i <= verification.DefaultMaxPending; i++ {
		require.Equal(t, http.StatusOK, vfSubmit(s, address(i)).Code, i)
	}

	assert.Equal(t, http.StatusTooManyRequests, vfSubmit(s, address(1000)).Code)
	body := asmGraphQL(s, "/graphql", vfMutation(address(1001)))
	assert.Equal(t, "TOO_MANY_PENDING", vfCode(t, body), body)
	close(v.gate)
	assert.NotContains(t, <-mutation, "errors")
}

func TestVerificationMutationCancelFreesTheSlot(t *testing.T) {
	v := newVFVerifier()
	store := &vfStore{}
	s := vfServer(t, v, store, 0)
	base := vfListen(t, s)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	answered := make(chan string, 1)
	go func() {
		body, err := vfPost(ctx, base, vfMutation(asmAddress))
		answered <- body
		done <- err
	}()
	select {
	case <-v.entered:
	case body := <-answered:
		t.Fatalf("answered before compiling: %q, %v", body, <-done)
	case <-time.After(asmWait):
		// A hang: no answer either. Show where everything is.
		var stacks strings.Builder
		_ = pprof.Lookup("goroutine").WriteTo(&stacks, 1)
		t.Fatalf("no answer and no compile:\n%s", stacks.String())
	}

	cancel()

	require.Error(t, <-done)
	vfWait(t, v.ended, "the compile to be cancelled")
	require.Eventually(t, func() bool {
		return vfSubmit(s, asmAddress).Code == http.StatusOK
	}, asmWait, 10*time.Millisecond, "the address can be submitted again")
	assert.Nil(t, store.record(asmAddress))
}

func TestVerificationMutationOutlastsTheWriteTimeout(t *testing.T) {
	v := newVFVerifier()
	s := vfServer(t, v, &vfStore{}, asmWait, func(c *Config) { c.ReadTimeout, c.WriteTimeout = vfShort, vfShort })
	base := vfListen(t, s)
	release := time.AfterFunc(vfSlow, func() { close(v.gate) })
	defer release.Stop()

	body, err := vfPost(context.Background(), base, vfMutation(asmAddress))

	require.NoError(t, err)
	assert.Contains(t, body, `"matchGrade":"exact"`)
}

func TestVerificationMutationTimeLimitStoresNothing(t *testing.T) {
	v := newVFVerifier()
	store := &vfStore{}
	s := vfServer(t, v, store, vfSlow, func(c *Config) { c.ReadTimeout, c.WriteTimeout = vfShort, vfShort })
	base := vfListen(t, s)

	body, err := vfPost(context.Background(), base, vfMutation(asmAddress))

	require.NoError(t, err)
	assert.Equal(t, "VERIFICATION_TIMEOUT", vfCode(t, body), body)
	assert.Contains(t, body, "verification took too long")
	assert.Nil(t, store.record(asmAddress))
	assert.Equal(t, http.StatusOK, vfSubmit(s, asmAddress).Code, "the slot is free")
}

// vfDelayed succeeds after delay unless its context ends first.
type vfDelayed struct {
	verifier.Verifier
	delay time.Duration
	calls atomic.Int32
}

func (v *vfDelayed) Verify(ctx context.Context, _ *verifier.VerificationRequest) (*verifier.VerificationResult, error) {
	v.calls.Add(1)
	select {
	case <-time.After(v.delay):
		return &verifier.VerificationResult{Success: true, ABI: "[]", MatchGrade: port.MatchGradeExact}, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// Each field alone fits the limit; the second gets only what the first left.
func TestVerificationFieldsOfOneRequestShareTheTimeLimit(t *testing.T) {
	v := &vfDelayed{delay: 700 * time.Millisecond}
	store := &vfStore{}
	s := vfServer(t, v, store, time.Second)
	other := common.BigToAddress(big.NewInt(7)).Hex()
	query := strings.TrimSuffix(vfMutation(asmAddress), " }") + " second: " +
		strings.TrimPrefix(vfMutation(other), "mutation { ")

	body := asmGraphQL(s, "/graphql", query)

	assert.Equal(t, "VERIFICATION_TIMEOUT", vfCode(t, body), body)
	assert.Contains(t, body, "this verification was not stored")
	assert.EqualValues(t, 2, v.calls.Load())
	assert.NotNil(t, store.record(asmAddress), "the first field stored its record")
	assert.Nil(t, store.record(other))
}

func TestVerificationStopCancelsRunningCompiles(t *testing.T) {
	v := newVFVerifier()
	store := &vfStore{}
	s := vfServer(t, v, store, time.Minute)
	base := vfListen(t, s)
	answer := make(chan string, 1)
	go func() {
		body, _ := vfPost(context.Background(), base, vfMutation(asmAddress))
		answer <- body
	}()
	vfWait(t, v.entered, "the mutation to compile")
	require.Equal(t, http.StatusOK, vfSubmit(s, common.BigToAddress(big.NewInt(7)).Hex()).Code)
	vfWait(t, v.entered, "the job to compile")

	stopped := make(chan error, 1)
	go func() { stopped <- s.Stop(context.Background()) }()

	select {
	case err := <-stopped:
		require.NoError(t, err)
	case <-time.After(asmWait):
		t.Fatal("Stop waited for the compile")
	}
	assert.Contains(t, <-answer, "verification failed")
	assert.Nil(t, store.record(asmAddress))
}

func TestVerificationWithoutVerifier(t *testing.T) {
	store := &vfStore{}
	s := asmServer(t, asmConfig(), store, nil)
	body := asmGraphQL(s, "/graphql", vfMutation(asmAddress))
	assert.Contains(t, body, "contract verifier is not configured")

	chains := asmServer(t, asmConfig(), nil, &ServerOptions{Verifier: openVFVerifier(), Chains: oneChain{store: store}})
	body = asmGraphQL(chains, "/chains/a/graphql", vfMutation(asmAddress))
	assert.Contains(t, body, "contract verifier is not configured")
}
