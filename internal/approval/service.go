// Package approval liga as aprovações do Azure DevOps às enquetes do WhatsApp.
package approval

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/robertocjunior/zenith-herald/internal/azure"
	"github.com/robertocjunior/zenith-herald/internal/config"
	"github.com/robertocjunior/zenith-herald/internal/store"
)

// Opções da enquete.
const (
	OptionApprove = "✅ Aprovar"
	OptionReject  = "❌ Recusar"
)

// commentPrefix identifica no Azure as decisões vindas da enquete.
const commentPrefix = "Via WhatsApp"

// O WhatsApp limita o título da enquete a 255 caracteres.
const maxTitle = 255

// Azure é a parte da API do Azure DevOps usada pelo serviço.
type Azure interface {
	WaitingRuns(ctx context.Context, pat string, pipelineIDs []int) ([]azure.Run, error)
	Approval(ctx context.Context, pat, id string) (azure.Approval, error)
	Build(ctx context.Context, pat string, id int) (azure.BuildResult, error)
	Decide(ctx context.Context, pat, id, status, comment string) error
}

// Sent identifica uma enquete entregue ao servidor do WhatsApp.
type Sent struct {
	MessageID string
	Chat      string
	// Recipient é o número canônico do destinatário (pode diferir do env no nono dígito).
	Recipient string
}

// Messenger envia mensagens pelo WhatsApp.
type Messenger interface {
	Ready() bool
	SendPoll(ctx context.Context, phone, title string, options []string) (Sent, error)
	Revoke(ctx context.Context, chat, messageID string) error
	SendText(ctx context.Context, chat, text string) error
	// SendLink envia um cartão clicável com título e descrição.
	SendLink(ctx context.Context, chat, title, description, url string) error
}

// Vote é um voto já decifrado e com remetente autenticado pelo WhatsApp.
type Vote struct {
	MessageID string
	Voter     string
	Selected  [][]byte
}

// Service concilia Azure DevOps e WhatsApp.
type Service struct {
	cfg   config.Config
	azure Azure
	wa    Messenger
	store *store.Store
	log   *slog.Logger

	mu       sync.Mutex // serializa varreduras e votos
	lastScan time.Time
	scanMu   sync.RWMutex
	warned   map[string]bool
}

// New cria o serviço.
func New(cfg config.Config, az Azure, wa Messenger, st *store.Store, log *slog.Logger) *Service {
	return &Service{cfg: cfg, azure: az, wa: wa, store: st, log: log, warned: map[string]bool{}}
}

// Run executa varreduras periódicas até o contexto encerrar.
func (s *Service) Run(ctx context.Context) {
	ticker := time.NewTicker(s.cfg.PollInterval)
	defer ticker.Stop()
	for {
		if err := s.Scan(ctx); err != nil && ctx.Err() == nil {
			s.log.Error("falha na varredura", "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// Healthy informa se houve varredura completa recentemente.
func (s *Service) Healthy() bool {
	s.scanMu.RLock()
	defer s.scanMu.RUnlock()
	return !s.lastScan.IsZero() && time.Since(s.lastScan) < 3*s.cfg.PollInterval+time.Minute
}

// Scan encerra enquetes já decididas e envia as novas.
func (s *Service) Scan(ctx context.Context) error {
	if !s.wa.Ready() {
		return errors.New("WhatsApp desconectado")
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	if err := errors.Join(s.closeDecided(ctx), s.sendResults(ctx), s.sendNew(ctx)); err != nil {
		return err
	}
	s.scanMu.Lock()
	s.lastScan = time.Now()
	s.scanMu.Unlock()
	return nil
}

func (s *Service) sendNew(ctx context.Context) error {
	runs, err := s.azure.WaitingRuns(ctx, string(s.cfg.AzurePAT), s.cfg.AzurePipelineIDs)
	if err != nil {
		return err
	}
	var errs []error
	for _, run := range runs {
		ap, err := s.azure.Approval(ctx, string(s.cfg.AzurePAT), run.ApprovalID)
		if errors.Is(err, azure.ErrNotFound) {
			continue
		}
		if err != nil {
			errs = append(errs, fmt.Errorf("ler aprovação da execução %d: %w", run.BuildID, err))
			continue
		}
		if ap.Status != azure.StatusPending {
			continue
		}
		s.warnUnmapped(ap)
		for _, person := range s.cfg.Approvers {
			if !canDecide(ap, person) {
				continue
			}
			if err := s.sendPoll(ctx, run, person); err != nil {
				errs = append(errs, fmt.Errorf("enviar enquete para %s: %w", person.Email, err))
			}
		}
	}
	return errors.Join(errs...)
}

func (s *Service) sendPoll(ctx context.Context, run azure.Run, person config.Approver) error {
	sent, err := s.store.Sent(ctx, run.ApprovalID, person.Email)
	if err != nil || sent {
		return err
	}
	msg, err := s.wa.SendPoll(ctx, person.Phone, pollTitle(run), []string{OptionApprove, OptionReject})
	if err != nil {
		return err
	}
	label := fmt.Sprintf("%s — %s", oneLine(run.Pipeline), oneLine(run.Number))
	err = s.store.Add(ctx, store.Poll{
		MessageID:  msg.MessageID,
		Chat:       msg.Chat,
		Recipient:  msg.Recipient,
		Email:      person.Email,
		ApprovalID: run.ApprovalID,
		Label:      label,
	}, store.Result{BuildID: run.BuildID, Email: person.Email, Chat: msg.Chat, Label: label, URL: run.URL})
	if err != nil {
		// Sem registro o voto não vale nada: retira a enquete.
		return errors.Join(err, s.wa.Revoke(ctx, msg.Chat, msg.MessageID))
	}
	s.log.Info("enquete enviada", "email", person.Email, "build_id", run.BuildID, "approval_id", run.ApprovalID)

	// O link é complementar: falha aqui não invalida nem reenvia a enquete.
	if run.URL != "" {
		if err := s.wa.SendLink(ctx, msg.Chat, oneLine(run.Pipeline), "Execução "+oneLine(run.Number), run.URL); err != nil {
			s.log.Warn("falha ao enviar link da execução", "email", person.Email, "error", err)
		}
	}
	return nil
}

// sendResults avisa quem recebeu a enquete se a execução aprovada deu certo.
func (s *Service) sendResults(ctx context.Context) error {
	results, err := s.store.PendingResults(ctx)
	if err != nil {
		return err
	}
	unfinished, err := s.store.Unfinished(ctx)
	if err != nil {
		return err
	}
	// O resultado só sai depois do aviso da decisão.
	waiting := map[string]bool{}
	for _, p := range unfinished {
		waiting[p.Email+"\n"+p.Label] = true
	}
	var errs []error
	for _, r := range results {
		if waiting[r.Email+"\n"+r.Label] {
			continue
		}
		if err := s.sendResult(ctx, r); err != nil {
			errs = append(errs, fmt.Errorf("avisar resultado da execução %d: %w", r.BuildID, err))
		}
	}
	return errors.Join(errs...)
}

func (s *Service) sendResult(ctx context.Context, r store.Result) error {
	build, err := s.azure.Build(ctx, string(s.cfg.AzurePAT), r.BuildID)
	if errors.Is(err, azure.ErrNotFound) {
		return s.store.DeleteResult(ctx, r.BuildID, r.Email)
	}
	if err != nil || !build.Finished() {
		return err
	}
	if err := s.wa.SendText(ctx, r.Chat, strings.TrimSpace(resultText(build.Result)+"\n"+r.Label+"\n"+r.URL)); err != nil {
		return err
	}
	s.log.Info("resultado avisado", "email", r.Email, "build_id", r.BuildID, "resultado", build.Result)
	return s.store.DeleteResult(ctx, r.BuildID, r.Email)
}

func resultText(result string) string {
	switch result {
	case "succeeded":
		return "🎉 *Deu certo:* execução concluída com sucesso"
	case "partiallySucceeded":
		return "⚠️ *Concluída com avisos:* confira a execução"
	case "failed":
		return "🔴 *Deu erro:* a execução falhou"
	case "canceled":
		return "⚪ *Cancelada:* a execução não foi até o fim"
	default:
		return "⚪ Execução encerrada (" + result + ")"
	}
}

func (s *Service) closeDecided(ctx context.Context) error {
	polls, err := s.store.Unfinished(ctx)
	if err != nil {
		return err
	}
	var errs []error
	for _, p := range polls {
		if err := s.closeIfDecided(ctx, p); err != nil {
			errs = append(errs, fmt.Errorf("encerrar enquete de %s: %w", p.Email, err))
		}
	}
	return errors.Join(errs...)
}

func (s *Service) closeIfDecided(ctx context.Context, p store.Poll) error {
	if p.State == store.StateOpen {
		ap, err := s.azure.Approval(ctx, string(s.cfg.AzurePAT), p.ApprovalID)
		switch {
		case errors.Is(err, azure.ErrNotFound):
			p.Outcome = "⚪ Execução não existe mais"
		case err != nil:
			return err
		default:
			person, ok := s.approver(p.Email)
			if ap.Status == azure.StatusPending && ok && canDecide(ap, person) {
				return nil
			}
			p.Outcome = outcome(ap)
			// Recusada ou expirada: a execução não roda e a própria decisão já é o resultado.
			if ap.Status != azure.StatusApproved && ap.Status != azure.StatusPending {
				if err := s.dropResult(ctx, p); err != nil {
					return err
				}
			}
		}
		// Primeiro invalida o voto; apagar a mensagem pode falhar e ser repetido.
		if err := s.store.SetState(ctx, p.MessageID, store.StateClosing, p.Outcome); err != nil {
			return err
		}
	}
	if err := s.wa.Revoke(ctx, p.Chat, p.MessageID); err != nil {
		return err
	}
	if err := s.wa.SendText(ctx, p.Chat, p.Outcome+"\n"+p.Label); err != nil {
		return err
	}
	s.log.Info("enquete encerrada", "email", p.Email, "approval_id", p.ApprovalID)
	return s.store.SetState(ctx, p.MessageID, store.StateDone, p.Outcome)
}

func (s *Service) dropResult(ctx context.Context, p store.Poll) error {
	results, err := s.store.PendingResults(ctx)
	if err != nil {
		return err
	}
	for _, r := range results {
		if r.Email == p.Email && r.Label == p.Label {
			return s.store.DeleteResult(ctx, r.BuildID, r.Email)
		}
	}
	return nil
}

// HandleVote aplica no Azure o voto recebido na enquete.
func (s *Service) HandleVote(ctx context.Context, v Vote) error {
	status := decision(v.Selected)
	if status == "" {
		return nil // voto desmarcado ou opção desconhecida
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	p, err := s.store.ByMessage(ctx, v.MessageID)
	if errors.Is(err, store.ErrNotFound) {
		return nil // enquete de outra origem
	}
	if err != nil {
		return err
	}
	if v.Voter == "" || v.Voter != p.Recipient {
		return fmt.Errorf("voto ignorado: remetente (%s) não é o destinatário da enquete", v.Voter)
	}
	if p.State != store.StateOpen {
		s.log.Info("voto ignorado: enquete já encerrada", "email", p.Email, "approval_id", p.ApprovalID)
		return nil
	}
	person, ok := s.approver(p.Email)
	if !ok {
		return fmt.Errorf("voto ignorado: %s não está mais no de-para", p.Email)
	}

	ap, err := s.azure.Approval(ctx, string(s.cfg.AzurePAT), p.ApprovalID)
	if err == nil && ap.Status == azure.StatusPending && canDecide(ap, person) {
		err = s.azure.Decide(ctx, string(person.PAT), p.ApprovalID, status, commentPrefix+" por "+person.Email)
		if err == nil {
			s.log.Info("decisão registrada", "email", p.Email, "approval_id", p.ApprovalID, "status", status)
		}
	}
	if err != nil && !errors.Is(err, azure.ErrNotFound) {
		text := "⚠️ Não consegui registrar seu voto no Azure. Vote de novo ou decida direto no Azure.\n" + p.Label
		return errors.Join(err, s.wa.SendText(ctx, p.Chat, text))
	}
	// Já decidido (agora ou antes, pelo Azure): encerra a enquete de todos.
	return s.closeDecided(ctx)
}

func (s *Service) approver(email string) (config.Approver, bool) {
	for _, a := range s.cfg.Approvers {
		if a.Email == email {
			return a, true
		}
	}
	return config.Approver{}, false
}

func (s *Service) warnUnmapped(ap azure.Approval) {
	for _, step := range ap.Steps {
		if step.Status != azure.StatusPending || s.mapped(step) {
			continue
		}
		name := step.AssignedApprover.DisplayName
		if !s.warned[name] {
			s.warned[name] = true
			s.log.Warn("aprovador do Azure sem de-para no env", "aprovador", name)
		}
	}
}

func (s *Service) mapped(step azure.Step) bool {
	for _, a := range s.cfg.Approvers {
		if assignedTo(step, a) {
			return true
		}
	}
	return false
}

// canDecide informa se há passo pendente da pessoa e se ela não está bloqueada.
func canDecide(ap azure.Approval, person config.Approver) bool {
	for _, b := range ap.BlockedApprovers {
		if strings.EqualFold(b.UniqueName, person.Email) {
			return false
		}
	}
	for _, step := range ap.Steps {
		if step.Status == azure.StatusPending && assignedTo(step, person) {
			return true
		}
	}
	return false
}

func assignedTo(step azure.Step, person config.Approver) bool {
	if strings.EqualFold(step.AssignedApprover.UniqueName, person.Email) {
		return true
	}
	for _, g := range person.Groups {
		if strings.EqualFold(step.AssignedApprover.DisplayName, g) {
			return true
		}
	}
	return false
}

func decision(selected [][]byte) string {
	if len(selected) != 1 {
		return ""
	}
	switch string(selected[0]) {
	case optionHash(OptionApprove):
		return azure.StatusApproved
	case optionHash(OptionReject):
		return azure.StatusRejected
	}
	return ""
}

func optionHash(option string) string {
	h := sha256.Sum256([]byte(option))
	return string(h[:])
}

func pollTitle(run azure.Run) string {
	var b strings.Builder
	fmt.Fprintf(&b, "🚀 Aprovar deploy?\n%s — %s\nBranch: %s\nPor: %s",
		truncate(oneLine(run.Pipeline), 50), truncate(oneLine(run.Number), 70),
		truncate(oneLine(run.Branch), 30), truncate(oneLine(run.RequestedFor), 30))
	if msg := oneLine(run.Message); msg != "" {
		b.WriteString("\n" + msg)
	}
	return truncate(b.String(), maxTitle)
}

func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }

func truncate(s string, limit int) string {
	r := []rune(s)
	if len(r) <= limit {
		return s
	}
	return string(r[:limit-1]) + "…"
}

func outcome(ap azure.Approval) string {
	who := ""
	for _, step := range ap.Steps {
		if step.ActualApprover == nil || (step.Status != azure.StatusApproved && step.Status != azure.StatusRejected) {
			continue
		}
		via := "Azure"
		if strings.HasPrefix(step.Comment, commentPrefix) {
			via = "WhatsApp"
		}
		who = fmt.Sprintf(" por %s (%s)", step.ActualApprover.DisplayName, via)
		if step.Status == ap.Status {
			break
		}
	}
	switch ap.Status {
	case azure.StatusApproved:
		return "✅ Aprovado" + who
	case azure.StatusRejected:
		return "❌ Recusado" + who
	case azure.StatusPending:
		return "✅ Decisão registrada" + who + ". Aguardando outros aprovadores"
	case "timedOut":
		return "⌛ Prazo de aprovação expirou"
	default:
		return "⚪ Aprovação encerrada no Azure (" + ap.Status + ")"
	}
}
