package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/ethclient"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"

	"github.com/0xmhha/indexer-go/internal/compiler"
	"github.com/0xmhha/indexer-go/internal/verifier"
	"github.com/0xmhha/indexer-go/pkg/core/port"
)

// vfPrivate marks the parts of an error that only the operator may read.
const vfPrivate = "placeholder"

// vfRefusingNode is a verifier whose node refuses connections and has a URL
// with user information, a path and a query.
func vfRefusingNode(t *testing.T) verifier.Verifier {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	address := ln.Addr().String()
	require.NoError(t, ln.Close())
	client, err := ethclient.Dial("http://" + vfPrivate + "-user@" + address + "/" + vfPrivate + "-path?q=" + vfPrivate + "-query")
	require.NoError(t, err)
	t.Cleanup(client.Close)
	solc, err := compiler.NewSolcCompiler(&compiler.Config{BinDir: t.TempDir(), MaxCompilationTime: 1})
	require.NoError(t, err)
	v, err := verifier.NewContractVerifier(verifier.DefaultConfig(solc, client))
	require.NoError(t, err)
	return v
}

// vfBrokenStore fails the operation it is told to.
type vfBrokenStore struct {
	vfStore
	check, save bool
}

func (s *vfBrokenStore) IsContractVerified(ctx context.Context, a common.Address) (bool, error) {
	if s.check {
		return false, errors.New(vfPrivate + " store detail")
	}
	return s.vfStore.IsContractVerified(ctx, a)
}

func (s *vfBrokenStore) SetContractVerification(ctx context.Context, r *port.ContractVerification) error {
	if s.save {
		return errors.New(vfPrivate + " store detail")
	}
	return s.vfStore.SetContractVerification(ctx, r)
}

func TestVerificationFailuresOfNodeAndStoreAnswerFixedMessages(t *testing.T) {
	const node, internal = "the node could not be read, retry later", "internal error"
	tests := []struct {
		name     string
		verifier func(*testing.T) verifier.Verifier
		store    *vfBrokenStore
		graphql  string
		job      string // empty: the submission itself is refused
	}{
		{"node", vfRefusingNode, &vfBrokenStore{}, "verification failed: " + node, "Verification failed: " + node},
		{"other verifier failure", func(*testing.T) verifier.Verifier { return vfFailing{} }, &vfBrokenStore{},
			"verification failed: " + internal, "Verification failed: " + internal},
		{"check", func(*testing.T) verifier.Verifier { return openVFVerifier() }, &vfBrokenStore{check: true},
			"failed to check contract verification", ""},
		{"save", func(*testing.T) verifier.Verifier { return openVFVerifier() }, &vfBrokenStore{save: true},
			"failed to store verification", "Failed to store verification result"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			core, logs := observer.New(zap.DebugLevel)
			s, err := NewServerWithOptions(asmConfig(), zap.New(core), tt.store, &ServerOptions{Verifier: tt.verifier(t)})
			require.NoError(t, err)
			t.Cleanup(func() { require.NoError(t, s.Stop(context.Background())) })

			answer := asmGraphQL(s, "/graphql", vfMutation(asmAddress))
			assert.Contains(t, answer, tt.graphql)
			assert.NotContains(t, answer, vfPrivate+"-")
			assert.NotContains(t, answer, vfPrivate+" ")

			submitted := vfSubmit(s, asmAddress)
			response := submitted.Body.String()
			if tt.job == "" {
				assert.Contains(t, response, "Failed to check contract verification")
			} else {
				require.Equal(t, http.StatusOK, submitted.Code)
				var guid struct{ Result string }
				require.NoError(t, json.Unmarshal(submitted.Body.Bytes(), &guid))
				require.Eventually(t, func() bool {
					response = asmDo(s, http.MethodGet, "/api?module=contract&action=checkverifystatus&guid="+guid.Result, "").Body.String()
					return !strings.Contains(response, "Pending in queue")
				}, asmWait, time.Millisecond)
				assert.Contains(t, response, tt.job)
			}
			assert.NotContains(t, response, vfPrivate)

			var text string
			for _, e := range logs.All() {
				text += fmt.Sprintln(e.Message, e.ContextMap())
			}
			for _, part := range []string{"-user", "-path", "-query"} {
				assert.NotContains(t, text, vfPrivate+part)
			}
			assert.Contains(t, text, "failed", "the cause is logged")
		})
	}
}

// vfFailing fails with a detail of the server's own.
type vfFailing struct{ verifier.Verifier }

func (vfFailing) Verify(context.Context, *verifier.VerificationRequest) (*verifier.VerificationResult, error) {
	return nil, errors.New(vfPrivate + " server detail")
}
