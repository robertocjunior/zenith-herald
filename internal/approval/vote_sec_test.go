package approval

import (
	"context"
	"testing"
)

func TestForgedVotesAreIgnored(t *testing.T) {
	t.Parallel()
	s, az, _ := setup(t, pending("ana@x.com", "bia@x.com"))
	scan(t, s)
	both := vote("msg-1", anaPhone, OptionApprove)
	both.Selected = append(both.Selected, []byte(optionHash(OptionReject)))
	for name, v := range map[string]Vote{
		"outro aprovador":      vote("msg-1", biaPhone, OptionApprove),
		"número desconhecido":  vote("msg-1", "5511900000000", OptionApprove),
		"remetente vazio":      vote("msg-1", "", OptionApprove),
		"enquete desconhecida": vote("msg-x", anaPhone, OptionApprove),
		"opção desconhecida":   vote("msg-1", anaPhone, "Outra"),
		"voto desmarcado":      {MessageID: "msg-1", Voter: anaPhone},
		"duas opções":          both,
	} {
		_ = s.HandleVote(context.Background(), v)
		if len(az.decisions) != 0 {
			t.Fatalf("%s: decisão aplicada: %+v", name, az.decisions)
		}
	}
}
