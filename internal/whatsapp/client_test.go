package whatsapp

import (
	"context"
	"io"
	"log/slog"
	"path/filepath"
	"testing"

	"go.mau.fi/whatsmeow/proto/waAdv"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
)

// Sem t.Parallel neste pacote: o logger global da libsignal não suporta sessões abertas em paralelo.
func TestOpenAndResolveSender(t *testing.T) {
	ctx := context.Background()
	c, err := Open(ctx, filepath.Join(t.TempDir(), "wa.db"), slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if c.Ready() {
		t.Error("sessão nova não pode estar pronta")
	}

	c.wa.Store.LIDs = c.container.LIDMap // preenchido pelo whatsmeow ao parear
	pn := types.NewJID("5511999990001", types.DefaultUserServer)
	lid := types.NewJID("123456789", types.HiddenUserServer)
	if got := c.phoneOf(ctx, lid, types.EmptyJID); got != "" {
		t.Errorf("LID desconhecido virou %q", got)
	}
	if err := c.wa.Store.LIDs.PutLIDMapping(ctx, lid, pn); err != nil {
		t.Fatal(err)
	}
	device := lid
	device.Device = 3
	for name, got := range map[string]string{
		"número":   c.phoneOf(ctx, pn, types.EmptyJID),
		"alt":      c.phoneOf(ctx, lid, pn),
		"mapeado":  c.phoneOf(ctx, lid, types.EmptyJID),
		"aparelho": c.phoneOf(ctx, device, types.EmptyJID),
	} {
		if got != pn.User {
			t.Errorf("%s: %q", name, got)
		}
	}
}

// Depois de desvinculado, o próximo início precisa voltar ao pareamento.
func TestLoggedOutSessionIsDeleted(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "wa.db")
	log := slog.New(slog.NewTextHandler(io.Discard, nil))

	open := func() *Client {
		c, err := Open(ctx, path, log)
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	c := open()
	jid := types.NewADJID("5511999990001", 0, 5)
	c.wa.Store.ID = &jid
	c.wa.Store.Account = &waAdv.ADVSignedDeviceIdentity{
		Details: []byte{1}, AccountSignatureKey: make([]byte, 32), AccountSignature: make([]byte, 64), DeviceSignature: make([]byte, 64),
	}
	if err := c.wa.Store.Save(ctx); err != nil {
		t.Fatal(err)
	}
	c.Close()

	c = open()
	if c.wa.Store.ID == nil {
		t.Fatal("reinício comum não pode perder a sessão")
	}
	c.handleEvent(&events.LoggedOut{})
	if err := <-c.Fatal(); err == nil {
		t.Error("desvínculo deveria encerrar o processo")
	}
	c.Close()

	c = open()
	defer c.Close()
	if c.wa.Store.ID != nil {
		t.Error("sessão desvinculada continuou gravada")
	}
}
