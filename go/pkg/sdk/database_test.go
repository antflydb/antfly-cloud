package sdk

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestSQLCredentialExchange(t *testing.T) {
	const org = "228b8a50-43c9-4ea4-9bf0-04a892c50a82"
	const instance = "12966d3f-922b-400c-81a2-70023f2ecce5"
	s := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/organizations/"+org+"/cloud/instances/"+instance+"/sql-credentials" || r.Method != "POST" || r.Header.Get("Authorization") != "Bearer cli" {
			t.Error("incorrect credential exchange")
			w.WriteHeader(400)
			return
		}
		_ = json.NewEncoder(w).Encode(SQLCredential{Username: instance, Password: "antfly_sql_example", ConnectUntil: time.Now().Add(time.Minute), SessionEnd: time.Now().Add(time.Hour)})
	}))
	defer s.Close()
	c, err := NewClient(s.URL+"/api/v1", "cli", s.Client())
	if err != nil {
		t.Fatal(err)
	}
	for _, ids := range [][2]string{
		{org, instance},
		{strings.ToUpper(org), strings.ToUpper(instance)},
		{strings.ReplaceAll(org, "-", ""), strings.ReplaceAll(instance, "-", "")},
	} {
		value, err := c.DatabaseCredential(t.Context(), ids[0], ids[1])
		if err != nil || value.Username != instance {
			t.Fatal("exchange failed", err)
		}
	}
}

func TestDatabaseCredentialSource(t *testing.T) {
	const org = "228b8a50-43c9-4ea4-9bf0-04a892c50a82"
	const instance = "12966d3f-922b-400c-81a2-70023f2ecce5"
	var parent, issued atomic.Int32
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		i := issued.Add(1)
		if r.Header.Get("Authorization") != fmt.Sprintf("Bearer login%d", i) {
			t.Error("stale parent credential")
		}
		end := time.Now().Add(time.Hour)
		if i == 3 {
			end = time.Time{}
		}
		json.NewEncoder(w).Encode(SQLCredential{Username: instance, Password: fmt.Sprintf("antfly_sql_%d", i), ConnectUntil: time.Now().Add(time.Minute), SessionEnd: end})
	}))
	defer server.Close()
	c, err := NewClientWithTokenSource(server.URL, func(context.Context) (string, error) { return fmt.Sprintf("login%d", parent.Add(1)), nil }, server.Client())
	if err != nil {
		t.Fatal(err)
	}
	source := c.DatabaseCredentialSource(org, instance)
	for i := 1; i <= 2; i++ {
		name, password, until, err := source(t.Context())
		if err != nil || name != instance || password != fmt.Sprintf("antfly_sql_%d", i) || time.Until(until) < time.Minute {
			t.Fatal("invalid credential or session deadline", err)
		}
	}
	if _, _, _, err := source(t.Context()); err == nil {
		t.Fatal("missing session deadline accepted")
	}
}

func TestSQLCredentialResponseBoundaries(t *testing.T) {
	const org = "228b8a50-43c9-4ea4-9bf0-04a892c50a82"
	const instance = "12966d3f-922b-400c-81a2-70023f2ecce5"
	value := SQLCredential{Username: instance, Password: "antfly_sql_example", ConnectUntil: time.Now().Add(time.Minute), SessionEnd: time.Now().Add(time.Hour)}
	body, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, body string
		valid      bool
	}{
		{"single", string(body) + "\n", true},
		{"extra-document", string(body) + "{}", false},
		{"oversized", string(body) + strings.Repeat(" ", 32<<10), false},
		{"empty-password", strings.Replace(string(body), "antfly_sql_example", "antfly_sql_", 1), false},
		{"invalid-password", strings.Replace(string(body), "antfly_sql_example", `antfly_sql_bad\u0000value`, 1), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(http.StatusOK)
				w.(http.Flusher).Flush()
				_, _ = fmt.Fprint(w, tc.body)
			}))
			defer server.Close()
			httpClient := server.Client()
			c, err := NewClientWithTokenSource(server.URL, func(ctx context.Context) (string, error) {
				deadline, ok := ctx.Deadline()
				if !ok || time.Until(deadline) > 30*time.Second {
					t.Error("exchange has no deadline")
				}
				return "login", nil
			}, httpClient)
			if err != nil {
				t.Fatal(err)
			}
			got, err := c.DatabaseCredential(t.Context(), org, instance)
			if (err == nil) != tc.valid || (!tc.valid && got != (SQLCredential{})) {
				t.Error("unexpected credential result")
			}
			if httpClient.Timeout != 0 || httpClient.CheckRedirect != nil {
				t.Error("changed shared HTTP client")
			}
		})
	}
}
