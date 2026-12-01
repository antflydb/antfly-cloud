package sdk

import (
	"context"
	"fmt"
	"net/http"
)

type ImportCapabilities struct {
	DefaultKnowledgeTable string `json:"default_knowledge_table"`
	Providers             []struct {
		Provider string   `json:"provider"`
		Modes    []string `json:"modes"`
	} `json:"providers"`
}

func (c *Client) ImportCapabilities(ctx context.Context, org, instance string) (ImportCapabilities, error) {
	base, err := sourceInstancePath(org, instance)
	if err != nil {
		return ImportCapabilities{}, err
	}
	var result struct {
		Data ImportCapabilities `json:"data"`
	}
	err = c.sourceDo(ctx, http.MethodGet, base+"/import-jobs/capabilities", nil, &result)
	return result.Data, err
}

// QueueSourceSync uses the source-run receipt so retrying the initial sync does
// not queue another run after an uncertain response.
func (c *Client) QueueSourceSync(ctx context.Context, org, instance, id, key string) error {
	if key == "" {
		return fmt.Errorf("a source-run idempotency key is required")
	}
	base, err := sourceInstancePath(org, instance)
	if err != nil {
		return err
	}
	if err := sourceID(id); err != nil {
		return err
	}
	return c.sourceDoWithCreationKey(ctx, http.MethodPost, base+"/sources/v1/sources/"+id+"/runs", map[string]string{"operation": "sync"}, nil, key)
}
