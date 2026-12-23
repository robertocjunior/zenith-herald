package whatsapp

import (
	"context"
	"io"
	"log/slog"
	"path/filepath"
	"testing"

	"go.mau.fi/whatsmeow/types"
)

func TestOpenAndResolveSender(t *testing.T) {
	t.Parallel()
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
