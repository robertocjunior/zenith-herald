package approval

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/robertocjunior/zenith-herald/internal/azure"
	"github.com/robertocjunior/zenith-herald/internal/config"
	"github.com/robertocjunior/zenith-herald/internal/store"
)

type decided struct{ pat, id, status string }

type fakeAzure struct {
	runs      []azure.Run
	approvals map[string]*azure.Approval
	decisions []decided
	decideErr error
	build     azure.BuildResult
}

func (f *fakeAzure) WaitingRuns(context.Context, string, []int) ([]azure.Run, error) {
	return f.runs, nil
}

func (f *fakeAzure) Approval(_ context.Context, _, id string) (azure.Approval, error) {
	ap, ok := f.approvals[id]
	if !ok {
		return azure.Approval{}, azure.ErrNotFound
	}
	return *ap, nil
}

func (f *fakeAzure) Build(context.Context, string, int) (azure.BuildResult, error) {
	return f.build, nil
}

func (f *fakeAzure) Decide(_ context.Context, pat, id, status, comment string) error {
	if f.decideErr != nil {
		return f.decideErr
	}
	f.decisions = append(f.decisions, decided{pat, id, status})
	f.finish(id, status, comment)
	return nil
}

func (f *fakeAzure) finish(id, status, comment string) {
	ap := f.approvals[id]
	ap.Status = status
	ap.Steps[0].Status = status
	ap.Steps[0].Comment = comment
	ap.Steps[0].ActualApprover = &azure.Identity{DisplayName: "Ana"}
}

type fakeWA struct {
	polls     []Sent
	titles    []string
	revoked   []string
	texts     []string
	links     []string
	linkErr   error
	revokeErr error
}

func (f *fakeWA) Ready() bool { return true }

func (f *fakeWA) SendPoll(_ context.Context, phone, title string, _ []string) (Sent, error) {
	s := Sent{MessageID: "msg-" + strconv.Itoa(len(f.polls)+1), Chat: phone + "@s.whatsapp.net", Recipient: phone}
	f.polls = append(f.polls, s)
	f.titles = append(f.titles, title)
	return s, nil
}

func (f *fakeWA) Revoke(_ context.Context, _, id string) error {
	if f.revokeErr != nil {
		return f.revokeErr
	}
	f.revoked = append(f.revoked, id)
	return nil
}

func (f *fakeWA) SendText(_ context.Context, _, text string) error {
	f.texts = append(f.texts, text)
	return nil
}

func (f *fakeWA) SendLink(_ context.Context, _, title, _, url string) error {
	f.links = append(f.links, title+" "+url)
	return f.linkErr
}

const (
	anaPhone = "5511999990001"
	biaPhone = "5511999990002"
)

func pending(names ...string) *azure.Approval {
	ap := &azure.Approval{ID: "ap-1", Status: azure.StatusPending}
	for _, n := range names {
		ap.Steps = append(ap.Steps, azure.Step{Status: azure.StatusPending, AssignedApprover: azure.Identity{DisplayName: n, UniqueName: n}})
	}
	return ap
}

func setup(t *testing.T, ap *azure.Approval) (*Service, *fakeAzure, *fakeWA) {
	t.Helper()
	st, err := store.Open(context.Background(), filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	az := &fakeAzure{
		runs:      []azure.Run{{ApprovalID: "ap-1", BuildID: 10, Number: "n1", Pipeline: "Deploy", Branch: "main", URL: "https://az/run/10"}},
		approvals: map[string]*azure.Approval{"ap-1": ap},
	}
	wa := &fakeWA{}
	cfg := config.Config{PollInterval: time.Second, AzurePAT: "leitura", Approvers: []config.Approver{
		{Email: "ana@x.com", Phone: anaPhone, PAT: "pat-ana"},
		{Email: "bia@x.com", Phone: biaPhone, PAT: "pat-bia", Groups: []string{`[P]\TI`}},
	}}
	return New(cfg, az, wa, st, slog.New(slog.NewTextHandler(io.Discard, nil))), az, wa
}

func scan(t *testing.T, s *Service) {
	t.Helper()
	if err := s.Scan(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func vote(msg, voter, option string) Vote {
	return Vote{MessageID: msg, Voter: voter, Selected: [][]byte{[]byte(optionHash(option))}}
}

func TestVoteApproves(t *testing.T) {
	t.Parallel()
	s, az, wa := setup(t, pending("ANA@x.com", "bia@x.com"))
	scan(t, s)
	scan(t, s) // não reenvia
	if len(wa.polls) != 2 || !s.Healthy() {
		t.Fatalf("enquetes = %d, saudável = %v", len(wa.polls), s.Healthy())
	}
	if err := s.HandleVote(context.Background(), vote("msg-2", biaPhone, OptionApprove)); err != nil {
		t.Fatal(err)
	}
	if len(az.decisions) != 1 || az.decisions[0] != (decided{"pat-bia", "ap-1", azure.StatusApproved}) {
		t.Errorf("decisões = %+v", az.decisions)
	}
	if len(wa.revoked) != 2 || len(wa.texts) != 2 || !strings.Contains(wa.texts[0], "(WhatsApp)") {
		t.Errorf("apagadas = %v, textos = %v", wa.revoked, wa.texts)
	}
	scan(t, s) // encerrada: não reenvia nem avisa de novo
	if len(wa.polls) != 2 || len(wa.texts) != 2 {
		t.Errorf("enquetes = %d, textos = %d", len(wa.polls), len(wa.texts))
	}
}

func TestVoteRejects(t *testing.T) {
	t.Parallel()
	s, az, wa := setup(t, pending("ana@x.com"))
	scan(t, s)
	if err := s.HandleVote(context.Background(), vote("msg-1", anaPhone, OptionReject)); err != nil {
		t.Fatal(err)
	}
	if len(az.decisions) != 1 || az.decisions[0].status != azure.StatusRejected || !strings.HasPrefix(wa.texts[0], "❌") {
		t.Errorf("decisões = %+v, textos = %v", az.decisions, wa.texts)
	}
}

func TestApprovedInAzureDisablesPoll(t *testing.T) {
	t.Parallel()
	s, az, wa := setup(t, pending("ana@x.com"))
	scan(t, s)
	az.finish("ap-1", azure.StatusApproved, "")
	wa.revokeErr = errors.New("sem rede")
	if err := s.Scan(context.Background()); err == nil {
		t.Fatal("falha ao apagar deveria ser reportada")
	}
	// Mesmo sem conseguir apagar a mensagem, o voto já não vale.
	if err := s.HandleVote(context.Background(), vote("msg-1", anaPhone, OptionReject)); err != nil {
		t.Fatal(err)
	}
	if len(az.decisions) != 0 {
		t.Fatalf("voto em enquete encerrada foi aplicado: %+v", az.decisions)
	}
	wa.revokeErr = nil
	scan(t, s)
	if len(wa.revoked) != 1 || len(wa.texts) != 1 || !strings.Contains(wa.texts[0], "Ana (Azure)") {
		t.Errorf("apagadas = %v, textos = %v", wa.revoked, wa.texts)
	}
}

// Decidido no Azure entre duas varreduras: o voto não pode sobrepor.
func TestVoteAfterAzureDecisionIsIgnored(t *testing.T) {
	t.Parallel()
	s, az, wa := setup(t, pending("ana@x.com"))
	scan(t, s)
	az.finish("ap-1", azure.StatusRejected, "")
	if err := s.HandleVote(context.Background(), vote("msg-1", anaPhone, OptionApprove)); err != nil {
		t.Fatal(err)
	}
	if len(az.decisions) != 0 || len(wa.revoked) != 1 {
		t.Errorf("decisões = %+v, apagadas = %v", az.decisions, wa.revoked)
	}
}

func TestDecideFailureKeepsPollOpen(t *testing.T) {
	t.Parallel()
	s, az, wa := setup(t, pending("ana@x.com"))
	scan(t, s)
	az.decideErr = errors.New("PAT vencido")
	if err := s.HandleVote(context.Background(), vote("msg-1", anaPhone, OptionApprove)); err == nil {
		t.Fatal("erro deveria ser reportado")
	}
	if len(wa.revoked) != 0 || len(wa.texts) != 1 || !strings.HasPrefix(wa.texts[0], "⚠️") {
		t.Fatalf("apagadas = %v, textos = %v", wa.revoked, wa.texts)
	}
	az.decideErr = nil
	if err := s.HandleVote(context.Background(), vote("msg-1", anaPhone, OptionApprove)); err != nil || len(az.decisions) != 1 {
		t.Errorf("novo voto: err = %v, decisões = %+v", err, az.decisions)
	}
}

func TestRecipients(t *testing.T) {
	t.Parallel()
	blocked := pending("ana@x.com", "bia@x.com")
	blocked.BlockedApprovers = []azure.Identity{{UniqueName: "ana@x.com"}}
	for name, tc := range map[string]struct {
		ap   *azure.Approval
		want string
	}{
		"grupo":        {pending(`[P]\TI`), biaPhone},
		"bloqueado":    {blocked, biaPhone},
		"sem de-para":  {pending("caio@x.com"), ""},
		"já concluída": {&azure.Approval{ID: "ap-1", Status: azure.StatusApproved}, ""},
	} {
		s, _, wa := setup(t, tc.ap)
		scan(t, s)
		got := ""
		for _, p := range wa.polls {
			got += p.Recipient
		}
		if got != tc.want {
			t.Errorf("%s: destinatários = %q, esperado %q", name, got, tc.want)
		}
	}
}

func TestResultMessage(t *testing.T) {
	t.Parallel()
	for result, want := range map[string]string{"succeeded": "Deu certo", "failed": "Deu erro", "canceled": "Cancelada"} {
		s, az, wa := setup(t, pending("ana@x.com"))
		scan(t, s)
		az.build = azure.BuildResult{Status: "inProgress"}
		if err := s.HandleVote(context.Background(), vote("msg-1", anaPhone, OptionApprove)); err != nil {
			t.Fatal(err)
		}
		scan(t, s)
		if len(wa.texts) != 1 {
			t.Fatalf("aviso antes do fim: %v", wa.texts)
		}
		az.build = azure.BuildResult{Status: "completed", Result: result}
		scan(t, s)
		scan(t, s) // avisa uma vez só
		if len(wa.texts) != 2 || !strings.Contains(wa.texts[1], want) || !strings.Contains(wa.texts[1], "https://az/run/10") {
			t.Errorf("%s: textos = %q", result, wa.texts)
		}
	}
}

func TestRejectedRunHasNoResultMessage(t *testing.T) {
	t.Parallel()
	s, az, wa := setup(t, pending("ana@x.com"))
	scan(t, s)
	az.finish("ap-1", azure.StatusRejected, "")
	az.build = azure.BuildResult{Status: "completed", Result: "failed"}
	scan(t, s)
	scan(t, s)
	if len(wa.texts) != 1 {
		t.Errorf("textos = %q", wa.texts)
	}
}

func TestRunLink(t *testing.T) {
	t.Parallel()
	s, _, wa := setup(t, pending("ana@x.com"))
	wa.linkErr = errors.New("sem rede")
	scan(t, s)
	scan(t, s) // falha no link não reenvia nada
	if len(wa.polls) != 1 || len(wa.links) != 1 || wa.links[0] != "Deploy https://az/run/10" {
		t.Errorf("enquetes = %d, links = %v", len(wa.polls), wa.links)
	}
}

func TestPollTitleLimit(t *testing.T) {
	t.Parallel()
	long := strings.Repeat("ação\n", 200)
	title := pollTitle(azure.Run{Pipeline: long, Number: long, Branch: long, RequestedFor: long, Message: long})
	if n := utf8.RuneCountInString(title); n > maxTitle {
		t.Errorf("título com %d caracteres", n)
	}
	if strings.Count(title, "\n") != 4 {
		t.Errorf("quebras de linha injetadas: %q", title)
	}
}
