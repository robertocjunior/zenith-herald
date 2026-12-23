# AGENTS.md — Diretrizes para Agentes (`zenith-herald`)

Antes de propor alterações, leia [SECURITY.md](SECURITY.md) e [docs/CONFIGURATION.md](docs/CONFIGURATION.md).

## Regras

1. **Testes:** comportamento de segurança fica em `*_sec_test.go` e fluxo de ponta a ponta em `qa_*_test.go`. Nada entra sem `gofmt`, `go vet ./...`, `go test -race -count=1 ./...` e `govulncheck ./...` verdes.
2. **Decisões:** só com o PAT do próprio votante, depois de conferir o remetente e reler a aprovação no Azure.
3. **Enquete encerrada:** o estado muda no banco antes de apagar a mensagem.
4. **Segredos:** PATs usam `config.Secret` e nunca vão para log ou banco.
5. **Dependências:** biblioteca padrão primeiro. Versões exatas no `go.mod` e Actions fixadas por SHA.
6. **Zero hardcode:** nenhum nome de organização, projeto, pipeline ou pessoa no código.
7. **Documentação:** variável nova entra em `internal/config/config.go`, `example.env` e `docs/CONFIGURATION.md`.
8. **Uma instância só:** a sessão do WhatsApp não aceita réplicas.
