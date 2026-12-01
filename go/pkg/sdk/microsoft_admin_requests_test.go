package sdk

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/google/uuid"
	"reflect"
)

func TestMicrosoftAdminRequestScopedReplayContract(t *testing.T) {
	org, instance, key, connection := uuid.NewString(), uuid.NewString(), uuid.NewString(), uuid.NewString()
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		adminRequestEqual(t, "/api/v1/organizations/"+org+"/cloud/instances/"+instance+"/provider-auths/microsoft_365/admin-requests/"+key, r.URL.Path)
		adminRequestEqual(t, "Bearer management-token", r.Header.Get("Authorization"))
		if r.Method == http.MethodPost {
			var body map[string]string
			adminRequestNoError(t, json.NewDecoder(r.Body).Decode(&body))
			adminRequestEqual(t, map[string]string{"provider_auth_id": connection}, body)
		} else {
			adminRequestEqual(t, http.MethodGet, r.Method)
			body, err := io.ReadAll(r.Body)
			adminRequestNoError(t, err)
			adminRequestEqual(t, 0, len(body))
		}
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"id":"`+key+`","status":"return_received","requester_name":"Pilot","share_url":"https://platform.test/approval","expires_at":"2026-12-01T00:00:00Z"}`)
	}))
	defer server.Close()
	client, err := NewClient(server.URL+"/api/v1", "management-token", server.Client())
	adminRequestNoError(t, err)
	created, err := client.CreateMicrosoftAdminRequest(context.Background(), org, instance, key, connection)
	adminRequestNoError(t, err)
	recovered, err := client.GetMicrosoftAdminRequest(context.Background(), org, instance, key)
	adminRequestNoError(t, err)
	adminRequestEqual(t, created, recovered)
	_, err = client.CreateMicrosoftAdminRequest(context.Background(), org, instance, "../token", connection)
	if err == nil {
		t.Fatal("expected invalid input rejection")
	}
	_, err = client.CreateMicrosoftAdminRequest(context.Background(), org, instance, key, uuid.Nil.String())
	if err == nil {
		t.Fatal("expected invalid input rejection")
	}
	adminRequestEqual(t, 2, calls)
}

func adminRequestEqual(t *testing.T, expected, actual any) {
	t.Helper()
	if !reflect.DeepEqual(expected, actual) {
		t.Fatalf("expected %#v, got %#v", expected, actual)
	}
}
func adminRequestNoError(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
