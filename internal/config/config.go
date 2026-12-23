package config

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

// maxApprovers limita a busca pelas variáveis APPROVER_<n>_*.
const maxApprovers = 50

// Secret é um valor sensível que nunca é impresso em logs ou mensagens de erro.
type Secret string

// String implementa fmt.Stringer sem revelar o valor.
func (Secret) String() string { return "[REDACTED]" }

// GoString implementa fmt.GoStringer sem revelar o valor.
func (Secret) GoString() string { return "[REDACTED]" }

// Approver é uma linha do de-para entre a identidade do Azure DevOps e o WhatsApp.
type Approver struct {
	Email string
	Phone string
	// PAT é do próprio aprovador: o Azure registra a decisão no nome dele.
	PAT Secret
	// Groups lista os grupos do Azure DevOps pelos quais a pessoa aprova.
	Groups []string
}

// Config centraliza e valida de forma fail-closed as configurações do bot.
type Config struct {
	LogLevel     string
	LogFormat    string
	DataDir      string
	HealthAddr   string
	PollInterval time.Duration

	WhatsAppPhone string

	AzureOrg         string
	AzureProject     string
	AzurePipelineIDs []int
	AzurePAT         Secret

	Approvers []Approver
}

// Load carrega as variáveis de ambiente do processo e aplica validação estrita.
func Load() (Config, error) {
	return LoadFromLookup(os.LookupEnv)
}

// LoadFromLookup carrega configurações a partir de uma função lookup (facilita testes isolados).
func LoadFromLookup(lookup func(string) (string, bool)) (Config, error) {
	get := func(key, fallback string) string {
		if v, ok := lookup(key); ok {
			if trimmed := strings.TrimSpace(v); trimmed != "" {
				return trimmed
			}
		}
		return fallback
	}

	cfg := Config{
		LogLevel:     strings.ToLower(get("LOG_LEVEL", "info")),
		LogFormat:    strings.ToLower(get("LOG_FORMAT", "json")),
		DataDir:      get("DATA_DIR", "data"),
		HealthAddr:   get("HEALTH_ADDR", "127.0.0.1:8080"),
		AzureOrg:     get("AZURE_ORG", ""),
		AzureProject: get("AZURE_PROJECT", ""),
		AzurePAT:     Secret(get("AZURE_PAT", "")),
	}

	secs, err := strconv.Atoi(get("POLL_INTERVAL_SECONDS", "20"))
	if err != nil || secs < 5 || secs > 3600 {
		return Config{}, errors.New("config: POLL_INTERVAL_SECONDS deve ser inteiro entre 5 e 3600")
	}
	cfg.PollInterval = time.Duration(secs) * time.Second

	if cfg.WhatsAppPhone, err = parsePhone(get("WHATSAPP_PHONE", "")); err != nil {
		return Config{}, fmt.Errorf("config: WHATSAPP_PHONE inválido: %w", err)
	}

	for _, item := range splitList(get("AZURE_PIPELINE_IDS", "")) {
		id, err := strconv.Atoi(item)
		if err != nil || id <= 0 {
			return Config{}, fmt.Errorf("config: AZURE_PIPELINE_IDS contém ID inválido (%q)", item)
		}
		cfg.AzurePipelineIDs = append(cfg.AzurePipelineIDs, id)
	}

	for i := 1; i <= maxApprovers; i++ {
		prefix := fmt.Sprintf("APPROVER_%d_", i)
		email := strings.ToLower(get(prefix+"EMAIL", ""))
		rawPhone := get(prefix+"PHONE", "")
		pat := get(prefix+"PAT", "")
		groups := splitList(get(prefix+"GROUPS", ""))
		if email == "" && rawPhone == "" && pat == "" && len(groups) == 0 {
			continue
		}
		if !strings.Contains(email, "@") {
			return Config{}, fmt.Errorf("config: %sEMAIL é obrigatório e deve ser um e-mail", prefix)
		}
		phone, err := parsePhone(rawPhone)
		if err != nil {
			return Config{}, fmt.Errorf("config: %sPHONE inválido: %w", prefix, err)
		}
		if pat == "" {
			return Config{}, fmt.Errorf("config: %sPAT é obrigatório", prefix)
		}
		cfg.Approvers = append(cfg.Approvers, Approver{Email: email, Phone: phone, PAT: Secret(pat), Groups: groups})
	}

	if err := cfg.validate(); err != nil {
		return Config{}, err
	}
	if cfg.AzurePAT == "" {
		cfg.AzurePAT = cfg.Approvers[0].PAT
	}
	return cfg, nil
}

func (c Config) validate() error {
	switch c.LogLevel {
	case "debug", "info", "warn", "error":
	default:
		return fmt.Errorf("config: LOG_LEVEL inválido (%q): esperado debug, info, warn ou error", c.LogLevel)
	}
	switch c.LogFormat {
	case "json", "text":
	default:
		return fmt.Errorf("config: LOG_FORMAT inválido (%q): esperado json ou text", c.LogFormat)
	}
	if _, _, err := net.SplitHostPort(c.HealthAddr); err != nil {
		return fmt.Errorf("config: HEALTH_ADDR inválido (%q): esperado host:porta", c.HealthAddr)
	}
	if c.AzureOrg == "" || url.PathEscape(c.AzureOrg) != c.AzureOrg {
		return errors.New("config: AZURE_ORG é obrigatório e deve ser só o nome da organização, sem URL")
	}
	if c.AzureProject == "" || strings.Contains(c.AzureProject, "/") {
		return errors.New("config: AZURE_PROJECT é obrigatório e deve ser só o nome do projeto, sem URL")
	}
	if len(c.AzurePipelineIDs) == 0 {
		return errors.New("config: AZURE_PIPELINE_IDS é obrigatório")
	}
	if len(c.Approvers) == 0 {
		return errors.New("config: cadastre ao menos um aprovador (APPROVER_1_EMAIL, APPROVER_1_PHONE, APPROVER_1_PAT)")
	}
	emails, phones := map[string]bool{}, map[string]bool{}
	for _, a := range c.Approvers {
		if emails[a.Email] {
			return fmt.Errorf("config: aprovador repetido (%s)", a.Email)
		}
		if phones[a.Phone] {
			return fmt.Errorf("config: telefone de %s já pertence a outro aprovador", a.Email)
		}
		emails[a.Email], phones[a.Phone] = true, true
	}
	return nil
}

// parsePhone aceita formatação livre e devolve só os dígitos, com DDI.
func parsePhone(raw string) (string, error) {
	var b strings.Builder
	for _, r := range raw {
		switch {
		case r >= '0' && r <= '9':
			b.WriteRune(r)
		case strings.ContainsRune("+-(). ", r):
		default:
			return "", fmt.Errorf("caractere %q não permitido", r)
		}
	}
	phone := b.String()
	if len(phone) < 10 || len(phone) > 15 || phone[0] == '0' {
		return "", errors.New("use DDI + DDD + número, ex.: 5511999999999")
	}
	return phone, nil
}

func splitList(raw string) []string {
	var out []string
	for _, item := range strings.Split(raw, ",") {
		if item = strings.TrimSpace(item); item != "" {
			out = append(out, item)
		}
	}
	return out
}
