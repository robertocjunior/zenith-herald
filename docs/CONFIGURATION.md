# Configuração

Toda a configuração vem de variáveis de ambiente. Valor ausente ou inválido impede a inicialização.

| Variável | Obrigatória | Padrão | Descrição |
| :--- | :---: | :--- | :--- |
| `WHATSAPP_PHONE` | sim | | Número da conta que envia as enquetes, com DDI |
| `AZURE_ORG` | sim | | Nome da organização, sem URL |
| `AZURE_PROJECT` | sim | | Nome do projeto, sem URL |
| `AZURE_PIPELINE_IDS` | sim | | `definitionId` dos pipelines, separados por vírgula |
| `AZURE_PAT` | não | PAT do aprovador 1 | PAT usado só para consulta |
| `POLL_INTERVAL_SECONDS` | não | `20` | Intervalo entre consultas (5 a 3600) |
| `APPROVER_<n>_EMAIL` | sim | | E-mail do aprovador no Azure DevOps |
| `APPROVER_<n>_PHONE` | sim | | WhatsApp do aprovador, com DDI |
| `APPROVER_<n>_PAT` | sim | | PAT do próprio aprovador |
| `APPROVER_<n>_GROUPS` | não | | Grupos do Azure pelos quais a pessoa aprova |
| `DATA_DIR` | não | `data` (`/data` no Docker) | Pasta da sessão do WhatsApp e das enquetes |
| `HEALTH_ADDR` | não | `127.0.0.1:8080` | Endereço do `/health` |
| `LOG_LEVEL` | não | `info` | `debug`, `info`, `warn` ou `error` |
| `LOG_FORMAT` | não | `json` | `json` ou `text` |

`<n>` vai de 1 a 50.

## PAT dos aprovadores

O Azure registra a aprovação no nome do dono do PAT. Por isso cada aprovador cria o seu, com os escopos:

- **Build:** Read & execute
- **Pipeline Resources:** Use

Na inicialização, o bot confere se o PAT pertence ao e-mail configurado e não sobe se for de outra pessoa. Se a organização restringe a criação de PATs, inclua o aprovador na lista de permissão.

## Aprovação atribuída a grupo

Informe em `APPROVER_<n>_GROUPS` o nome do grupo exatamente como aparece na aprovação, por exemplo `[MeuProjeto]\Aprovadores`. Se uma aprovação tiver alguém fora do de-para, o log mostra `aprovador do Azure sem de-para no env` com o nome.
