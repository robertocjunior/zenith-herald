package config

import (
	"fmt"
	"maps"
	"strings"
	"testing"
	"time"
)

func validEnv() map[string]string {
	return map[string]string{
		"WHATSAPP_PHONE":     "+55 (11) 98888-0000",
		"AZURE_ORG":          "minha-org",
		"AZURE_PROJECT":      "Meu Projeto",
		"AZURE_PIPELINE_IDS": "1, 7",
		"APPROVER_1_EMAIL":   "Ana@Exemplo.com",
		"APPROVER_1_PHONE":   "5511999990001",
		"APPROVER_1_PAT":     "pat-ana",
		"APPROVER_3_EMAIL":   "bia@exemplo.com",
		"APPROVER_3_PHONE":   "5511999990002",
		"APPROVER_3_PAT":     "pat-bia",
		"APPROVER_3_GROUPS":  `[Proj]\Aprovadores, [Proj]\TI`,
	}
}

func load(env map[string]string) (Config, error) {
	return LoadFromLookup(func(k string) (string, bool) { v, ok := env[k]; return v, ok })
}

func TestLoad_Valid(t *testing.T) {
	t.Parallel()
	cfg, err := load(validEnv())
	if err != nil {
		t.Fatal(err)
	}
	if cfg.WhatsAppPhone != "5511988880000" || cfg.PollInterval != 20*time.Second {
		t.Errorf("telefone/intervalo inesperados: %q %v", cfg.WhatsAppPhone, cfg.PollInterval)
	}
	if len(cfg.Approvers) != 2 || cfg.Approvers[0].Email != "ana@exemplo.com" || len(cfg.Approvers[1].Groups) != 2 {
		t.Errorf("aprovadores inesperados: %+v", cfg.Approvers)
	}
	if cfg.AzurePAT != "pat-ana" {
		t.Error("AZURE_PAT vazio deveria usar o PAT do primeiro aprovador")
	}
}

func TestLoad_Invalid(t *testing.T) {
	t.Parallel()
	for key, value := range map[string]string{
		"WHATSAPP_PHONE":        "",
		"AZURE_ORG":             "https://dev.azure.com/minha-org",
		"AZURE_PROJECT":         "",
		"AZURE_PIPELINE_IDS":    "abc",
		"APPROVER_1_PHONE":      "011999990001",
		"APPROVER_1_PAT":        "",
		"APPROVER_1_EMAIL":      "",
		"APPROVER_3_EMAIL":      "ana@exemplo.com",
		"APPROVER_3_PHONE":      "5511999990001",
		"POLL_INTERVAL_SECONDS": "0",
		"LOG_LEVEL":             "verbose",
		"HEALTH_ADDR":           "8080",
	} {
		env := maps.Clone(validEnv())
		env[key] = value
		if _, err := load(env); err == nil {
			t.Errorf("%s=%q deveria falhar", key, value)
		}
	}
}

func TestSecret_NeverPrinted(t *testing.T) {
	t.Parallel()
	cfg, err := load(validEnv())
	if err != nil {
		t.Fatal(err)
	}
	for _, format := range []string{"%v", "%+v", "%#v", "%s"} {
		if out := fmt.Sprintf(format, cfg); strings.Contains(out, "pat-ana") {
			t.Errorf("PAT vazou com %s", format)
		}
	}
}
