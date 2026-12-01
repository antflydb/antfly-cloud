package sdk

import (
	"context"
	"fmt"
	"net/http"
	"net/url"

	"github.com/antflydb/antfly-cloud/go/pkg/sdk/oapi"
	"github.com/google/uuid"
)

type MicrosoftAdminRequest = oapi.MicrosoftAdminRequest

// CreateMicrosoftAdminRequest preserves the supplied request key on retries.
// Creating a request does not establish approval or a Microsoft connection.
func (c *Client) CreateMicrosoftAdminRequest(ctx context.Context, org, instance, key, connection string) (MicrosoftAdminRequest, error) {
	return c.microsoftAdminRequest(ctx, http.MethodPost, org, instance, key, connection)
}

func (c *Client) GetMicrosoftAdminRequest(ctx context.Context, org, instance, key string) (MicrosoftAdminRequest, error) {
	return c.microsoftAdminRequest(ctx, http.MethodGet, org, instance, key, "")
}

func (c *Client) microsoftAdminRequest(ctx context.Context, method, org, instance, key, connection string) (MicrosoftAdminRequest, error) {
	var result MicrosoftAdminRequest
	base, err := sourceInstancePath(org, instance)
	if err != nil {
		return result, err
	}
	parsed, err := uuid.Parse(key)
	if err != nil || parsed == uuid.Nil {
		return result, fmt.Errorf("approval request key must be a UUID")
	}
	var body any
	if method == http.MethodPost {
		input := map[string]string{}
		if connection != "" {
			id, err := uuid.Parse(connection)
			if err != nil || id == uuid.Nil {
				return result, fmt.Errorf("source connection ID must be a UUID")
			}
			input["provider_auth_id"] = id.String()
		}
		body = input
	}
	err = c.sourceDo(ctx, method, base+"/provider-auths/microsoft_365/admin-requests/"+url.PathEscape(parsed.String()), body, &result)
	return result, err
}
