<div align="center">

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/assets/logo-dark.svg">
  <img src="docs/assets/logo.svg" alt="Pássaro do Zenith Herald" height="160">
</picture>

<br><br>

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/assets/name-dark.svg">
  <img src="docs/assets/name.svg" alt="ZENITH" height="36">
</picture>

# Herald

[![CI](https://github.com/robertocjunior/zenith-herald/actions/workflows/ci.yml/badge.svg)](https://github.com/robertocjunior/zenith-herald/actions/workflows/ci.yml)
[![License: AGPL-3.0](https://img.shields.io/badge/license-AGPL--3.0-A463F2)](LICENSE)

</div>

Bot de WhatsApp em Go que envia uma enquete aos aprovadores quando um pipeline do Azure DevOps para em uma aprovação de ambiente.

- **Votou na enquete:** o bot aprova ou recusa no Azure, no nome de quem votou.
- **A execução terminou:** quem recebeu a enquete é avisado se deu certo ou não.
- **Decidiram pelo Azure:** o bot apaga a enquete, avisa quem decidiu e ignora votos atrasados.

## Como funciona

1. A cada `POLL_INTERVAL_SECONDS`, o bot procura execuções em andamento dos pipelines configurados com aprovação aberta.
2. Cada aprovador pendente que está no de-para do `.env` recebe a enquete `✅ Aprovar` / `❌ Recusar` e um cartão com o link da execução.
3. O voto só vale se vier do número que recebeu a enquete e se a aprovação ainda estiver pendente.

O Azure DevOps não informa o telefone dos usuários, por isso o de-para fica no `.env`.

> **Recusar é definitivo.** Tem o mesmo efeito do botão *Reject* do Azure: a execução é encerrada.

## Início rápido

1. Baixe os arquivos, crie o `.env` e preencha:
   ```bash
   git clone https://github.com/robertocjunior/zenith-herald.git
   cd zenith-herald
   cp example.env .env
   ```
2. Suba o bot:
   ```bash
   docker compose pull
   docker compose up -d
   ```
   Para compilar em vez de baixar a imagem, use `docker compose up --build -d`.
3. Pegue o código de pareamento no log:
   ```bash
   docker compose logs -f bot
   ```
4. No celular da conta do bot, abra **Aparelhos conectados > Conectar aparelho > Conectar com número de telefone** e digite o código. Se ele expirar, outro sai no log.

A sessão fica no volume `zenith-herald-data`; só é preciso parear de novo se o aparelho for desvinculado.

Para rodar sem Docker, exporte as variáveis do `.env` e execute `go run ./cmd/bot`.

## Documentação

- [docs/CONFIGURATION.md](docs/CONFIGURATION.md) — variáveis de ambiente e PATs
- [SECURITY.md](SECURITY.md) — modelo de segurança
- [AGENTS.md](AGENTS.md) — regras de desenvolvimento
- [CHANGELOG.md](CHANGELOG.md) — histórico

## Aviso

Projeto independente, sem vínculo com WhatsApp ou Microsoft. Usa o [whatsmeow](https://github.com/tulir/whatsmeow), um cliente não oficial: a conta pode ser bloqueada, então use um número dedicado.

## Licença

Veja [LICENSE](LICENSE).
