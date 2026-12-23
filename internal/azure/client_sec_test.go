package azure

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
)

// PAT inválido faz o Azure redirecionar para o login: não pode virar sucesso nem vazar o PAT.
func TestInvalidPATIsNeverSuccess(t *testing.T) {
	t.Parallel()
	for _, status := range []int{http.StatusFound, http.StatusNonAuthoritativeInfo, http.StatusUnauthorized, http.StatusForbidden} {
		followed := false
		c := newServer(t, map[string]http.HandlerFunc{
			"/org/": func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Location", "/login")
				w.WriteHeader(status)
				_, _ = w.Write([]byte(`{"value":[{"id":"ap-1"}]}`))
			},
			"/login": func(http.ResponseWriter, *http.Request) { followed = true },
		})
		err := c.Decide(context.Background(), "segredo", "ap-1", StatusApproved, "")
		if err == nil || strings.Contains(err.Error(), "segredo") {
			t.Errorf("HTTP %d: err = %v", status, err)
		}
		if followed {
			t.Errorf("HTTP %d: redirecionamento seguido", status)
		}
	}
}

func TestApprovalNotFound(t *testing.T) {
	t.Parallel()
	c := newServer(t, nil)
	if _, err := c.Approval(context.Background(), "p", "../../x"); !errors.Is(err, ErrNotFound) {
		t.Errorf("err = %v", err)
	}
}
