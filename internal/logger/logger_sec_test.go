package logger

import (
	"bytes"
	"strings"
	"testing"
)

func TestRedactsSensitiveKeys(t *testing.T) {
	t.Parallel()
	var buf bytes.Buffer
	NewWithWriter(&buf, "info", "json").Info("x", "pat", "s1", "azure_pat", "s2", "authorization", "s3", "path", "visivel")
	out := buf.String()
	for _, secret := range []string{"s1", "s2", "s3"} {
		if strings.Contains(out, secret) {
			t.Errorf("%s vazou: %s", secret, out)
		}
	}
	if !strings.Contains(out, "visivel") {
		t.Error("campo comum não deveria ser ocultado")
	}
}
