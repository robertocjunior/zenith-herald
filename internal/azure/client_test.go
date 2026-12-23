package azure

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func newServer(t *testing.T, routes map[string]http.HandlerFunc) *Client {
	t.Helper()
	mux := http.NewServeMux()
	for pattern, h := range routes {
		mux.HandleFunc(pattern, h)
	}
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return NewWithBaseURL(srv.URL+"/org", "Meu Projeto")
}

func reply(body string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(body)) }
}

func TestWaitingRuns(t *testing.T) {
	t.Parallel()
	c := newServer(t, map[string]http.HandlerFunc{
		"GET /org/Meu Projeto/_apis/build/builds": func(w http.ResponseWriter, r *http.Request) {
			if got := r.URL.Query().Get("definitions"); got != "1,7" {
				t.Errorf("definitions = %q", got)
			}
			if _, pat, _ := r.BasicAuth(); pat != "segredo" {
				t.Error("PAT não enviado")
			}
			_, _ = w.Write([]byte(`{"value":[{"id":10,"buildNumber":"2026.1","sourceBranch":"refs/heads/main",
				"requestedFor":{"displayName":"Ana"},"definition":{"name":"Deploy"},"triggerInfo":{"ci.message":"corrige x"},"_links":{"web":{"href":"https://az/run/10"}}}]}`))
		},
		"GET /org/Meu Projeto/_apis/build/builds/10/timeline": reply(`{"records":[
			{"id":"feito","type":"Checkpoint.Approval","state":"completed"},
			{"id":"lock","type":"Checkpoint.ExclusiveLock","state":"inProgress"},
			{"id":"ap-1","type":"Checkpoint.Approval","state":"inProgress"}]}`),
	})
	runs, err := c.WaitingRuns(context.Background(), "segredo", []int{1, 7})
	if err != nil {
		t.Fatal(err)
	}
	want := Run{ApprovalID: "ap-1", BuildID: 10, Number: "2026.1", Pipeline: "Deploy", Branch: "main", RequestedFor: "Ana", Message: "corrige x", URL: "https://az/run/10"}
	if len(runs) != 1 || runs[0] != want {
		t.Errorf("runs = %+v", runs)
	}
}

func TestBuild(t *testing.T) {
	t.Parallel()
	c := newServer(t, map[string]http.HandlerFunc{
		"GET /org/Meu Projeto/_apis/build/builds/10": reply(`{"id":10,"status":"completed","result":"failed"}`),
	})
	if b, err := c.Build(context.Background(), "p", 10); err != nil || !b.Finished() || b.Result != "failed" {
		t.Errorf("build = %+v, err = %v", b, err)
	}
}

func TestDecide(t *testing.T) {
	t.Parallel()
	c := newServer(t, map[string]http.HandlerFunc{
		"PATCH /org/Meu Projeto/_apis/pipelines/approvals": func(w http.ResponseWriter, r *http.Request) {
			var in []map[string]string
			if err := json.NewDecoder(r.Body).Decode(&in); err != nil || len(in) != 1 ||
				in[0]["approvalId"] == "" || in[0]["status"] != "approved" {
				t.Errorf("corpo inesperado: %v %v", in, err)
			}
			_, _ = w.Write([]byte(`{"count":1,"value":[{"id":"AP-1","status":"approved"}]}`))
		},
	})
	if err := c.Decide(context.Background(), "p", "ap-1", StatusApproved, "ok"); err != nil {
		t.Fatal(err)
	}
	if err := c.Decide(context.Background(), "p", "ap-1", "skipped", "ok"); err == nil {
		t.Error("status fora de approved/rejected deveria falhar")
	}
	if err := c.Decide(context.Background(), "p", "outra", StatusApproved, "ok"); err == nil {
		t.Error("resposta de outra aprovação deveria falhar")
	}
}

func TestAuthenticatedEmail(t *testing.T) {
	t.Parallel()
	c := newServer(t, map[string]http.HandlerFunc{
		"GET /org/_apis/connectionData": reply(`{"authenticatedUser":{"properties":{"Account":{"$type":"System.String","$value":"Ana@Exemplo.com"}}}}`),
	})
	if email, err := c.AuthenticatedEmail(context.Background(), "p"); err != nil || email != "ana@exemplo.com" {
		t.Errorf("email = %q, err = %v", email, err)
	}
}
