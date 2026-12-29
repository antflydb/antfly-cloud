package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
)

func TestTUIRefreshFollowsSelection(t *testing.T) {
	const first, second = managementTestInstance, managementTestSource
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.HasSuffix(r.URL.Path, "/instances"):
			io.WriteString(w, `{"data":[{"id":"`+second+`","name":"Beta"},{"id":"`+first+`","name":"Alpha"}]}`)
		case strings.HasSuffix(r.URL.Path, "/usage"):
			io.WriteString(w, `{"totals":{"queries":7}}`)
		case strings.HasSuffix(r.URL.Path, second+"/metrics"):
			io.WriteString(w, `{"document_count":22}`)
		case strings.HasSuffix(r.URL.Path, second+"/events"):
			io.WriteString(w, `{"data":[{"message":"beta event"}]}`)
		default:
			t.Errorf("wrong instance: %s", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	client, err := NewClient(srv.URL+"/api/v1", "test", srv.Client())
	if err != nil {
		t.Fatal(err)
	}
	m := tuiModel{st: &appState{client: client, timeout: time.Second}, org: Organization{ID: managementTestOrg}, loading: true, snap: tuiSnapshot{
		Instances: []CloudInstance{{ID: first, Name: "Alpha"}, {ID: second, Name: "Beta"}},
		Metrics:   &InstanceMetrics{DocumentCount: 11}, Events: []ProvisioningEvent{{Message: "alpha event"}},
	}}
	old := snapshotMsg(m.snap)
	next, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	if cmd != nil || strings.Contains(next.View().Content, "docs=11") || strings.Contains(next.View().Content, "alpha event") {
		t.Fatal("selection showed stale data or started an overlapping fetch")
	}
	next, cmd = next.Update(old)
	if cmd == nil || !strings.Contains(next.View().Content, "Selected: Beta") || strings.Contains(next.View().Content, "docs=11") {
		t.Fatal("old poll replaced new selection")
	}
	next, _ = next.Update(cmd())
	for _, want := range []string{"Selected: Beta", "docs=22", "beta event"} {
		if !strings.Contains(next.View().Content, want) {
			t.Fatalf("missing %q after reordering: %s", want, next.View().Content)
		}
	}
}

func TestTUIRejectsNonpositivePoll(t *testing.T) {
	for _, value := range []string{"0", "-1s"} {
		cmd := newTUICommand(func(bool) (*appState, error) { t.Fatal("started invalid poll"); return nil, nil })
		cmd.SetArgs([]string{"--poll=" + value})
		cmd.SetErr(io.Discard)
		if err := cmd.Execute(); err == nil || !strings.Contains(err.Error(), "--poll") {
			t.Fatalf("poll=%s: %v", value, err)
		}
	}
}
