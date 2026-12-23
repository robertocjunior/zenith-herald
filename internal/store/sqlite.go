// Package store persiste as enquetes enviadas para sobreviver a reinícios.
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	_ "modernc.org/sqlite" // driver SQLite em Go puro (sem CGO)
)

const schema = `
CREATE TABLE IF NOT EXISTS polls (
	message_id  TEXT PRIMARY KEY,
	chat        TEXT NOT NULL,
	recipient   TEXT NOT NULL,
	email       TEXT NOT NULL,
	approval_id TEXT NOT NULL,
	label       TEXT NOT NULL,
	state       TEXT NOT NULL CHECK (state IN ('open', 'closing', 'done')),
	outcome     TEXT NOT NULL DEFAULT '',
	created_at  TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP
);
CREATE UNIQUE INDEX IF NOT EXISTS polls_approver ON polls (approval_id, email);
CREATE INDEX IF NOT EXISTS polls_state ON polls (state);`

// Estados de uma enquete.
const (
	StateOpen    = "open"    // aceita voto
	StateClosing = "closing" // já não aceita voto; falta apagar e avisar
	StateDone    = "done"
)

// ErrNotFound indica que a enquete não existe.
var ErrNotFound = errors.New("store: enquete não encontrada")

// Poll é uma enquete enviada a um aprovador.
type Poll struct {
	MessageID  string
	Chat       string
	Recipient  string
	Email      string
	ApprovalID string
	Label      string
	State      string
	Outcome    string
}

// Store guarda enquetes em SQLite.
type Store struct{ db *sql.DB }

// Open abre (ou cria) o banco no caminho informado.
func Open(ctx context.Context, path string) (*Store, error) {
	db, err := sql.Open("sqlite", "file:"+path+"?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)")
	if err != nil {
		return nil, fmt.Errorf("store: %w", err)
	}
	db.SetMaxOpenConns(1)
	if _, err := db.ExecContext(ctx, schema); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("store: %w", err)
	}
	return &Store{db: db}, nil
}

// Close fecha o banco.
func (s *Store) Close() error { return s.db.Close() }

const columns = `message_id, chat, recipient, email, approval_id, label, state, outcome`

func scan(row interface{ Scan(...any) error }) (Poll, error) {
	var p Poll
	err := row.Scan(&p.MessageID, &p.Chat, &p.Recipient, &p.Email, &p.ApprovalID, &p.Label, &p.State, &p.Outcome)
	if errors.Is(err, sql.ErrNoRows) {
		return Poll{}, ErrNotFound
	}
	return p, err
}

// Add grava uma enquete aberta.
func (s *Store) Add(ctx context.Context, p Poll) error {
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO polls (message_id, chat, recipient, email, approval_id, label, state) VALUES (?, ?, ?, ?, ?, ?, 'open')`,
		p.MessageID, p.Chat, p.Recipient, p.Email, p.ApprovalID, p.Label)
	return err
}

// ByMessage busca pelo ID da mensagem do WhatsApp.
func (s *Store) ByMessage(ctx context.Context, id string) (Poll, error) {
	return scan(s.db.QueryRowContext(ctx, `SELECT `+columns+` FROM polls WHERE message_id = ?`, id))
}

// Sent informa se o aprovador já recebeu enquete desta aprovação.
func (s *Store) Sent(ctx context.Context, approvalID, email string) (bool, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM polls WHERE approval_id = ? AND email = ?`, approvalID, email).Scan(&n)
	return n > 0, err
}

// Unfinished lista as enquetes abertas ou em encerramento.
func (s *Store) Unfinished(ctx context.Context) ([]Poll, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+columns+` FROM polls WHERE state <> 'done' ORDER BY created_at, message_id`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []Poll
	for rows.Next() {
		p, err := scan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// SetState muda o estado e o resultado exibido ao aprovador.
func (s *Store) SetState(ctx context.Context, messageID, state, outcome string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE polls SET state = ?, outcome = ? WHERE message_id = ?`, state, outcome, messageID)
	return err
}
