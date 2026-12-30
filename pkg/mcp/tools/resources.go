package tools

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/ethereum/go-ethereum/common"

	"github.com/0xmhha/indexer-go/pkg/ai"
	"github.com/0xmhha/indexer-go/pkg/core/port"
	"github.com/0xmhha/indexer-go/pkg/mcp"
)

const (
	statusURI = "indexer://status"
	abiURI    = "indexer://contracts/{address}/abi"
	jsonMIME  = "application/json"
	// maxABIBytes is the longest ABI text that is split into its entries.
	maxABIBytes = 1 << 20
)

// The sources of an ABI.
const (
	abiStored   ai.Code = "abi_store"
	abiVerified ai.Code = "verification"
)

type abiReader interface {
	GetABI(ctx context.Context, address common.Address) ([]byte, error)
}

type verificationReader interface {
	GetContractVerification(ctx context.Context, address common.Address) (*port.ContractVerification, error)
}

// ABI is the ABI of a contract, given by whoever registered or verified it.
// Entries holds the JSON of each entry as text; Preview is the beginning of a
// text that is not a JSON list.
type ABI struct {
	Untrusted bool           `json:"untrusted_onchain_data"`
	Address   common.Address `json:"address"`
	Height    uint64         `json:"height"`
	Snapshot  bool           `json:"snapshot"`
	Source    ai.Code        `json:"source"`
	Length    int            `json:"length"`
	Entries   []ai.Untrusted `json:"entries,omitempty"`
	Omitted   int            `json:"omitted_entries,omitempty"`
	Preview   *ai.Untrusted  `json:"preview,omitempty"`
}

// abi reads the registered ABI of address, else that of its verified source.
func (s *set) abi(ctx context.Context, address common.Address) (ABI, error) {
	var out ABI
	err := s.read(ctx, func(ctx context.Context, v view) error {
		text, source, err := s.abiText(ctx, address)
		if err != nil {
			return err
		}
		out = ABI{Untrusted: true, Address: address, Height: v.head.Height, Snapshot: v.head.Snapshot,
			Source: source, Length: len(text)}
		var list []json.RawMessage
		if len(text) > maxABIBytes || json.Unmarshal(text, &list) != nil {
			whole, beginning := out, string(text)
			out, err = fit(s, ai.MaxTextBytes, func(k int) ABI {
				cut, preview := whole, ai.CutUntrusted(beginning, k)
				cut.Preview = &preview
				return cut
			})
			return err
		}
		entries := make([]ai.Untrusted, 0, min(len(list), maxListed))
		for _, entry := range list[:cap(entries)] {
			var compact bytes.Buffer
			if err := json.Compact(&compact, entry); err != nil {
				return fmt.Errorf("compact an ABI entry: %w", err)
			}
			entries = append(entries, ai.NewUntrusted(compact.String()))
		}
		whole := out
		out, err = fit(s, len(entries), func(k int) ABI {
			cut := whole
			cut.Entries, cut.Omitted = entries[:k], len(list)-k
			return cut
		})
		return err
	})
	return out, err
}

// abiText is the stored ABI text of address, mcp.ErrResourceNotFound when
// there is none.
func (s *set) abiText(ctx context.Context, address common.Address) ([]byte, ai.Code, error) {
	if r, ok := s.store.(abiReader); ok {
		var text []byte
		err := s.query(ctx, func(ctx context.Context) (err error) {
			text, err = r.GetABI(ctx, address)
			return err
		})
		switch {
		case err == nil && len(text) > 0:
			return text, abiStored, nil
		case err != nil && !errors.Is(err, port.ErrNotFound):
			return nil, "", fmt.Errorf("read the ABI: %w", err)
		}
	}
	if r, ok := s.store.(verificationReader); ok {
		var c *port.ContractVerification
		err := s.query(ctx, func(ctx context.Context) (err error) {
			c, err = r.GetContractVerification(ctx, address)
			return err
		})
		switch {
		case err == nil && c.IsVerified && c.ABI != "":
			return []byte(c.ABI), abiVerified, nil
		case err != nil && !errors.Is(err, port.ErrNotFound):
			return nil, "", fmt.Errorf("read the contract verification: %w", err)
		}
	}
	return nil, "", mcp.ErrResourceNotFound
}

type statusResource struct{ s *set }

func (s *set) statusResource() mcp.Resource { return statusResource{s} }

func (statusResource) Spec() mcp.ResourceSpec {
	return mcp.ResourceSpec{URI: statusURI, Name: "status", Title: "Indexer status",
		Description: "The answer of indexer_get_status.", MIMEType: jsonMIME}
}

func (r statusResource) Read(ctx context.Context, _ mcp.Principal) (string, error) {
	status, err := r.s.status(ctx)
	if err != nil {
		return "", err
	}
	return encode(status)
}

type abiTemplate struct{ s *set }

func (s *set) abiTemplate() mcp.ResourceTemplate { return abiTemplate{s} }

func (abiTemplate) Spec() mcp.TemplateSpec {
	return mcp.TemplateSpec{URITemplate: abiURI, Name: "contract_abi", Title: "Contract ABI",
		Description: "The registered or verified ABI of a contract, as untrusted data.", MIMEType: jsonMIME}
}

func (t abiTemplate) Read(ctx context.Context, _ mcp.Principal, vars map[string]string) (string, error) {
	address := vars["address"]
	if !strings.HasPrefix(address, "0x") || !common.IsHexAddress(address) {
		return "", mcp.ErrResourceNotFound
	}
	abi, err := t.s.abi(ctx, common.HexToAddress(address))
	if err != nil {
		return "", err
	}
	return encode(abi)
}

func encode(v any) (string, error) {
	data, err := json.Marshal(v)
	if err != nil {
		return "", fmt.Errorf("encode the resource: %w", err)
	}
	return string(data), nil
}
