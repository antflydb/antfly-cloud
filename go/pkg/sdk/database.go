package sdk

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// SQLCredential is an expiring PostgreSQL login. Never log Password.
type SQLCredential struct {
	Username     string    `json:"username"`
	Password     string    `json:"password"`
	ConnectUntil time.Time `json:"connect_until"`
	SessionEnd   time.Time `json:"session_end"`
}

// DatabaseCredential exchanges a CLI device grant for one database login.
func (c *Client) DatabaseCredential(ctx context.Context, orgID, instanceID string) (SQLCredential, error) {
	var result SQLCredential
	org, err := parseUUID(orgID, "org")
	if err != nil {
		return result, err
	}
	instance, err := parseUUID(instanceID, "instance")
	if err != nil {
		return result, err
	}
	// The gateway returns the canonical UUID as the PostgreSQL username.
	orgID, instanceID = org.String(), instance.String()
	base, err := url.Parse(c.sourceBase)
	if err != nil || base.Scheme != "https" || base.Host == "" || base.User != nil {
		return result, errors.New("database credentials require HTTPS")
	}
	endpoint := base.JoinPath("organizations", orgID, "cloud", "instances", instanceID, "sql-credentials")
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint.String(), nil)
	if err != nil {
		return result, err
	}
	bearer, err := c.token(ctx)
	if err != nil {
		return result, err
	}
	req.Header.Set("Authorization", "Bearer "+bearer)
	client := &http.Client{Timeout: c.sourceHTTP.Timeout, Transport: c.sourceHTTP.Transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		return result, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return result, fmt.Errorf("database credential exchange failed (%d), check login and instance access", resp.StatusCode)
	}
	if json.NewDecoder(resp.Body).Decode(&result) != nil || result.Username != instanceID || !strings.HasPrefix(result.Password, "antfly_sql_") || !result.ConnectUntil.After(time.Now()) || result.SessionEnd.Before(result.ConnectUntil) {
		return SQLCredential{}, errors.New("invalid database credential response")
	}
	return result, nil
}

// DatabaseCredentialSource is a pool hook scoped to a single organization and
// instance. Use NewClientWithTokenSource to refresh the parent CLI login too.
// Supply the returned function to pgxauth.Configure before creating the pool.
func (c *Client) DatabaseCredentialSource(orgID, instanceID string) func(context.Context) (string, string, time.Time, error) {
	return func(ctx context.Context) (string, string, time.Time, error) {
		login, err := c.DatabaseCredential(ctx, orgID, instanceID)
		if err != nil {
			return "", "", time.Time{}, err
		}
		return login.Username, login.Password, login.SessionEnd, nil
	}
}
