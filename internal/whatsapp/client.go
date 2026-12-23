// Package whatsapp conecta o bot ao WhatsApp por código de pareamento e trata enquetes.
package whatsapp

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync/atomic"
	"time"

	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/store/sqlstore"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	waLog "go.mau.fi/whatsmeow/util/log"
	_ "modernc.org/sqlite" // driver SQLite em Go puro (sem CGO)

	"github.com/robertocjunior/zenith-herald/internal/approval"
)

const (
	pairDisplayName = "Chrome (Linux)" // o servidor só aceita "Navegador (SO)"
	pairRetryMin    = 30 * time.Second
	pairRetryMax    = 15 * time.Minute
	voteTimeout     = 2 * time.Minute
)

// Client envolve o whatsmeow.
type Client struct {
	wa        *whatsmeow.Client
	container *sqlstore.Container
	log       *slog.Logger
	onVote    func(context.Context, approval.Vote) error
	fatal     chan error
	loggedOut atomic.Bool
}

// Open abre a sessão gravada em path (ou cria uma nova, ainda sem pareamento).
func Open(ctx context.Context, path string, log *slog.Logger) (*Client, error) {
	dsn := "file:" + path + "?_pragma=foreign_keys(1)&_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)"
	container, err := sqlstore.New(ctx, "sqlite", dsn, slogAdapter{log.With("module", "wa-store")})
	if err != nil {
		return nil, fmt.Errorf("whatsapp: abrir sessão: %w", err)
	}
	device, err := container.GetFirstDevice(ctx)
	if err != nil {
		_ = container.Close()
		return nil, fmt.Errorf("whatsapp: ler sessão: %w", err)
	}
	c := &Client{
		wa:        whatsmeow.NewClient(device, slogAdapter{log.With("module", "whatsapp")}),
		container: container,
		log:       log,
		fatal:     make(chan error, 1),
	}
	c.wa.AddEventHandler(c.handleEvent)
	return c, nil
}

// OnVote registra quem recebe os votos. Deve ser chamado antes de Connect.
func (c *Client) OnVote(fn func(context.Context, approval.Vote) error) { c.onVote = fn }

// Fatal avisa quando a sessão morreu e o processo precisa reiniciar para parear de novo.
func (c *Client) Fatal() <-chan error { return c.fatal }

// Close desconecta e fecha a sessão. Uma sessão desvinculada é apagada aqui: a remoção
// feita pelo whatsmeow pode ser cancelada pelo encerramento, e o bot nunca mais parearia.
func (c *Client) Close() {
	c.wa.Disconnect()
	if c.loggedOut.Load() && c.wa.Store.ID != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := c.wa.Store.Delete(ctx); err != nil {
			c.log.Error("falha ao apagar sessão desvinculada", "error", err)
		}
	}
	_ = c.container.Close()
}

// Ready informa se há conexão autenticada.
func (c *Client) Ready() bool { return c.wa.IsConnected() && c.wa.IsLoggedIn() }

// Connect conecta; sem sessão, pareia o número por código até conseguir.
func (c *Client) Connect(ctx context.Context, phone string) error {
	if c.wa.Store.ID != nil {
		c.wa.InitialAutoReconnect = true // sem rede no boot, continua tentando em segundo plano
		if err := c.wa.ConnectContext(ctx); err != nil {
			return fmt.Errorf("whatsapp: conectar: %w", err)
		}
		return nil
	}
	for wait := pairRetryMin; ; wait = min(wait*2, pairRetryMax) {
		err := c.pair(ctx, phone)
		if err == nil {
			c.log.Info("WhatsApp pareado")
			return nil
		}
		c.wa.Disconnect()
		if ctx.Err() != nil {
			return ctx.Err()
		}
		c.log.Warn("pareamento não concluído; novo código em breve", "error", err, "espera", wait.String())
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(wait):
		}
	}
}

func (c *Client) pair(ctx context.Context, phone string) error {
	// Só a espera do pareamento usa qrCtx: a conexão precisa continuar viva depois do sucesso.
	qrCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	items, err := c.wa.GetQRChannel(qrCtx)
	if err != nil {
		return err
	}
	if err := c.wa.ConnectContext(ctx); err != nil {
		return err
	}
	requested := false
	for item := range items {
		switch item.Event {
		case whatsmeow.QRChannelEventCode:
			// O primeiro QR só sinaliza que a conexão está pronta para pedir o código.
			if requested {
				continue
			}
			requested = true
			code, err := c.wa.PairPhone(ctx, phone, true, whatsmeow.PairClientChrome, pairDisplayName)
			if err != nil {
				return fmt.Errorf("pedir código: %w", err)
			}
			c.log.Info("digite o código no WhatsApp: Aparelhos conectados > Conectar aparelho > Conectar com número de telefone", "codigo", code)
		case whatsmeow.QRChannelSuccess.Event:
			return nil
		default:
			if item.Error != nil {
				return item.Error
			}
			return errors.New(item.Event)
		}
	}
	return errors.New("conexão encerrada antes do pareamento")
}

func (c *Client) handleEvent(evt any) {
	switch e := evt.(type) {
	case *events.Connected:
		c.log.Info("WhatsApp conectado")
	case *events.Disconnected:
		c.log.Warn("WhatsApp desconectado")
	case *events.TemporaryBan:
		c.log.Error("WhatsApp bloqueado temporariamente", "motivo", e.String())
	case *events.LoggedOut:
		c.loggedOut.Store(true)
		c.fail(errors.New("aparelho desvinculado do WhatsApp"))
	case *events.StreamReplaced:
		c.fail(errors.New("sessão do WhatsApp aberta em outro processo"))
	case *events.ClientOutdated:
		c.fail(errors.New("versão do whatsmeow recusada pelo WhatsApp: atualize a dependência"))
	case *events.Message:
		if e.Message.GetPollUpdateMessage() != nil {
			go c.handleVote(e)
		}
	}
}

func (c *Client) fail(err error) {
	select {
	case c.fatal <- err:
	default:
	}
}

func (c *Client) handleVote(e *events.Message) {
	ctx, cancel := context.WithTimeout(context.Background(), voteTimeout)
	defer cancel()
	vote, err := c.wa.DecryptPollVote(ctx, e)
	if err != nil {
		c.log.Error("falha ao decifrar voto", "error", err)
		return
	}
	err = c.onVote(ctx, approval.Vote{
		MessageID: e.Message.GetPollUpdateMessage().GetPollCreationMessageKey().GetID(),
		Voter:     c.phoneOf(ctx, e.Info.Sender, e.Info.SenderAlt),
		Selected:  vote.GetSelectedOptions(),
	})
	if err != nil {
		c.log.Error("falha ao processar voto", "error", err)
	}
}

// phoneOf resolve o número do remetente, que pode vir como LID (identidade oculta).
func (c *Client) phoneOf(ctx context.Context, sender, alt types.JID) string {
	for _, jid := range []types.JID{sender, alt} {
		if jid.Server == types.DefaultUserServer {
			return jid.User
		}
	}
	if own := c.wa.Store.GetLID(); !own.IsEmpty() && sender.User == own.User {
		return c.wa.Store.GetJID().User
	}
	pn, err := c.wa.Store.LIDs.GetPNForLID(ctx, sender.ToNonAD())
	if err != nil {
		c.log.Error("falha ao resolver remetente do voto", "error", err)
		return ""
	}
	return pn.User
}

// SendPoll envia uma enquete de escolha única.
func (c *Client) SendPoll(ctx context.Context, phone, title string, options []string) (approval.Sent, error) {
	// A consulta devolve o número canônico (no Brasil, contas antigas não têm o nono dígito).
	found, err := c.wa.IsOnWhatsApp(ctx, []string{"+" + phone})
	if err != nil {
		return approval.Sent{}, fmt.Errorf("whatsapp: consultar número: %w", err)
	}
	if len(found) == 0 || !found[0].IsIn {
		return approval.Sent{}, errors.New("whatsapp: número não tem WhatsApp")
	}
	to := found[0].JID
	if to.Server != types.DefaultUserServer {
		to = found[0].PhoneNumber
	}
	if to.Server != types.DefaultUserServer || to.User == "" {
		return approval.Sent{}, errors.New("whatsapp: número canônico não informado pelo servidor")
	}
	resp, err := c.wa.SendMessage(ctx, to, c.wa.BuildPollCreation(title, options, 1))
	if err != nil {
		return approval.Sent{}, fmt.Errorf("whatsapp: enviar enquete: %w", err)
	}
	return approval.Sent{MessageID: resp.ID, Chat: to.String(), Recipient: to.User}, nil
}

// Revoke apaga a mensagem para todos.
func (c *Client) Revoke(ctx context.Context, chat, messageID string) error {
	to, err := types.ParseJID(chat)
	if err != nil {
		return fmt.Errorf("whatsapp: %w", err)
	}
	if _, err := c.wa.SendMessage(ctx, to, c.wa.BuildRevoke(to, types.EmptyJID, messageID)); err != nil {
		return fmt.Errorf("whatsapp: apagar enquete: %w", err)
	}
	return nil
}

// SendText envia um texto simples.
func (c *Client) SendText(ctx context.Context, chat, text string) error {
	to, err := types.ParseJID(chat)
	if err != nil {
		return fmt.Errorf("whatsapp: %w", err)
	}
	if _, err := c.wa.SendMessage(ctx, to, &waE2E.Message{Conversation: &text}); err != nil {
		return fmt.Errorf("whatsapp: enviar texto: %w", err)
	}
	return nil
}

// SendLink envia um cartão de link; o WhatsApp exige que a URL também apareça no texto.
func (c *Client) SendLink(ctx context.Context, chat, title, description, url string) error {
	to, err := types.ParseJID(chat)
	if err != nil {
		return fmt.Errorf("whatsapp: %w", err)
	}
	text := "🔗 *" + title + "*\n" + url
	msg := &waE2E.Message{ExtendedTextMessage: &waE2E.ExtendedTextMessage{
		Text:        &text,
		MatchedText: &url,
		Title:       &title,
		Description: &description,
	}}
	if _, err := c.wa.SendMessage(ctx, to, msg); err != nil {
		return fmt.Errorf("whatsapp: enviar link: %w", err)
	}
	return nil
}

// slogAdapter encaminha os logs do whatsmeow para o slog.
type slogAdapter struct{ log *slog.Logger }

func (a slogAdapter) Errorf(msg string, args ...any) { a.log.Error(fmt.Sprintf(msg, args...)) }
func (a slogAdapter) Warnf(msg string, args ...any)  { a.log.Warn(fmt.Sprintf(msg, args...)) }
func (a slogAdapter) Infof(msg string, args ...any)  { a.log.Info(fmt.Sprintf(msg, args...)) }
func (a slogAdapter) Debugf(msg string, args ...any) { a.log.Debug(fmt.Sprintf(msg, args...)) }
func (a slogAdapter) Sub(module string) waLog.Logger {
	return slogAdapter{a.log.With("sub", module)}
}
