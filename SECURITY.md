# Política de Segurança — Zenith Herald

## Modelo

| Risco | Proteção |
| :--- | :--- |
| Voto de outra pessoa | O remetente do voto tem de ser o destinatário da enquete; o voto é cifrado e autenticado pelo WhatsApp |
| Decisão no nome errado | Cada decisão usa o PAT do próprio aprovador, e o dono do PAT é conferido na inicialização |
| Voto atrasado | A aprovação é relida no Azure antes de decidir; enquete encerrada não aceita voto, mesmo que a mensagem não tenha sido apagada |
| PAT inválido | Redirecionamento para login é tratado como erro, nunca como sucesso |
| Segredo em log | O tipo `Secret` nunca imprime o valor, e o logger oculta campos sensíveis |

## Pontos de atenção

- Quem controla o WhatsApp de um aprovador pode aprovar deploys. Use verificação em duas etapas nas contas.
- O volume de dados contém a sessão do WhatsApp, e o `.env` contém os PATs. Restrinja o acesso ao servidor.
- O código de pareamento sai no log, mas só funciona no celular do número configurado.
- O whatsmeow é um cliente não oficial. O WhatsApp pode bloquear a conta: use um número dedicado.

## Container

Binário estático, usuário não-root, sistema de arquivos somente leitura, sem capabilities e sem porta publicada.

## Reporte de vulnerabilidades

Use **Security > Report a vulnerability** no GitHub. Não abra issue pública.
