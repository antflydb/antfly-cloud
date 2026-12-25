package sdk

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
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
	// Include parent refresh and the full response body in the exchange
	// deadline, even when the supplied HTTP client has no timeout.
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	endpoint := base.JoinPath("organizations", orgID, "cloud", "instances", instanceID, "sql-credentials")
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint.String(), nil)
	if err != nil {
		return result, err
	}
	bearer, err := c.token(ctx)
	if err != nil {
		return result, err
	}
	if bearer == "" || strings.ContainsAny(bearer, "\r\n") {
		return result, errors.New("invalid bearer token")
	}
	req.Header.Set("Authorization", "Bearer "+bearer)
	req.Header.Set("User-Agent", UserAgent)
	client := &http.Client{Timeout: c.sourceHTTP.Timeout, Transport: c.sourceHTTP.Transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		return result, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return result, fmt.Errorf("database credential exchange failed (%d), check login and instance access", resp.StatusCode)
	}
	// The gateway returns four small fields. Read through EOF so a valid
	// prefix cannot hide an oversized or concatenated response.
	const maxResponse = 8 << 10
	const passwordPrefix = "antfly_sql_"
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponse+1))
	if err != nil {
		return SQLCredential{}, fmt.Errorf("read database credential response: %w", err)
	}
	if len(body) > maxResponse || json.Unmarshal(body, &result) != nil ||
		result.Username != instanceID || !strings.HasPrefix(result.Password, passwordPrefix) ||
		len(result.Password) <= len(passwordPrefix) || len(result.Password) > 256 ||
		strings.ContainsAny(result.Password, "\x00\r\n") ||
		!result.ConnectUntil.After(time.Now()) || result.SessionEnd.Before(result.ConnectUntil) {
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
