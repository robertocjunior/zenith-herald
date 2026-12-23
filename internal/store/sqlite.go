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
CREATE INDEX IF NOT EXISTS polls_state ON polls (state);
CREATE TABLE IF NOT EXISTS results (
	build_id INTEGER NOT NULL,
	email    TEXT NOT NULL,
	chat     TEXT NOT NULL,
	label    TEXT NOT NULL,
	url      TEXT NOT NULL,
	PRIMARY KEY (build_id, email)
);`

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

// Result é o aviso de resultado que um aprovador ainda vai receber.
type Result struct {
	BuildID int
	Email   string
	Chat    string
	Label   string
	URL     string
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

// Add grava uma enquete aberta e o aviso de resultado da execução.
func (s *Store) Add(ctx context.Context, p Poll, r Result) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	_, err = tx.ExecContext(ctx,
		`INSERT INTO polls (message_id, chat, recipient, email, approval_id, label, state) VALUES (?, ?, ?, ?, ?, ?, 'open')`,
		p.MessageID, p.Chat, p.Recipient, p.Email, p.ApprovalID, p.Label)
	if err != nil {
		return err
	}
	// Uma execução com várias aprovações gera um único aviso por pessoa.
	_, err = tx.ExecContext(ctx,
		`INSERT OR REPLACE INTO results (build_id, email, chat, label, url) VALUES (?, ?, ?, ?, ?)`,
		r.BuildID, r.Email, r.Chat, r.Label, r.URL)
	if err != nil {
		return err
	}
	return tx.Commit()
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

// PendingResults lista os avisos de resultado ainda não enviados.
func (s *Store) PendingResults(ctx context.Context) ([]Result, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT build_id, email, chat, label, url FROM results ORDER BY build_id, email`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []Result
	for rows.Next() {
		var r Result
		if err := rows.Scan(&r.BuildID, &r.Email, &r.Chat, &r.Label, &r.URL); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// DeleteResult remove um aviso enviado ou que perdeu o sentido.
func (s *Store) DeleteResult(ctx context.Context, buildID int, email string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM results WHERE build_id = ? AND email = ?`, buildID, email)
	return err
}

// SetState muda o estado e o resultado exibido ao aprovador.
func (s *Store) SetState(ctx context.Context, messageID, state, outcome string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE polls SET state = ?, outcome = ? WHERE message_id = ?`, state, outcome, messageID)
	return err
}
