# Regras do Argos

O Argos é uma CLI em Go que vigia disco, serviços HTTP, Postgres e filas em tabela, avisa por desktop ou webhook, confere com `verify` o que entra no repositório e, com `guard`, responde aos agentes antes que eles ajam. Segue o molde do Souei (`~/projetos/project-map`).

## Proteção

O Argos protege o próprio repositório. Num clone novo, ligue os hooks: `git config core.hooksPath .githooks`.

- `commit-msg` aplica o [argos.toml](argos.toml) ao que está no stage.
- `pre-push` confere todos os commits que saem, em qualquer branch, e roda [scripts/check.sh](scripts/check.sh) numa cópia de cada um. O CI repete em toda branch.
- Não use `--no-verify`. Uma exceção vai na mensagem do commit, com o motivo: `Argos-Allow: <regra> - <motivo>`.

## Antes de compilar

```sh
gofmt -l cmd internal
go vet ./...
go test -race ./...
go build -o "$HOME/.local/bin/argos" ./cmd/argos
```

- Mudou uma consulta SQL? Rode com `ARGOS_TEST_DATABASE_URL` apontando para um Postgres **descartável**: os testes recriam o schema `public`. O comando está em [TESTING.md](TESTING.md#postgres).
- Mudou `npm/`? Rode `npm/build.sh binaries && node npm/pack.mjs binaries dist --all && node npm/smoke.mjs dist linux-x64`.

## O que não pode mudar sem combinar

- O Argos observa e pode recusar: um commit, um push ou a ação de um agente que o usuário ligou. Agir (congelar, encerrar, reiniciar) exige autorização explícita na configuração; veja o [roteiro](docs/roadmap.md).
- Falha de medição é `unknown`, nunca `ok` nem zero.
- As regras nativas de `verify` sobre o conteúdo do repositório leem do Git e bloqueiam se a leitura falhar. Não editam, movem nem adicionam arquivos. Já `[[verify.command]]` executa `sh` na raiz do projeto com as permissões do usuário. Revise os comandos e scripts: eles podem alterar arquivos e o stage.
- Nenhum sensor escreve no alvo. Consultas rodam em transação somente leitura.
- Mensagens não levam endereços, senhas nem linhas de comando.
- Permissão é só do usuário: nenhum comando que libera algo roda dentro de um agente, e o que `guard` não consegue verificar pergunta ou recusa.
- Os códigos de saída (0, 1, 2, 3), as chaves do `argos.toml` e os campos do JSON são contrato com quem usa.
- Nada de regra específica de um projeto no código. O que muda entre projetos vai no `argos.toml`.

## Código

- Nomes no código em inglês. Mensagens em inglês **e** português: o texto em inglês é a chave, e a tradução vai em `internal/lang/pt.go`. Comando, opção, chave do `argos.toml`, nome de regra, JSON e código de saída não mudam com o idioma. Um pacote por responsabilidade, sem `utils`.
- Sensor novo: struct em `internal/config`, implementação em `internal/probe`, tabela em `docs/usage.md`.
- Regra nova: struct em `internal/config/verify.go`, implementação em `internal/verify`, tabela em `docs/usage.md`. Regra de segredo vai em `internal/verify/secrets.toml`.
- Regra nova para agentes: implementação em `internal/policy`, com a forma normal e os desvios em `policy_test.go`, e linha na tabela de `docs/usage.md`.
- Nos testes, monte segredos falsos em partes, para o próprio `verify` não os acusar.
- Teste novo cobre um caso de borda ou um erro que alguém perceberia, não a implementação.

## Documentação e commits

- README, `docs/` e changelog em inglês. Mudou o `README.md`? Atualize o `README.pt-BR.md`.
- Mudança visível entra no `CHANGELOG.md`, em **[Unreleased]**, sob Breaking Changes, Added, Changed, Fixed ou Removed.
- O [argos.toml](argos.toml) barra o commit que esquece um documento: código pede `CHANGELOG.md`, comando ou opção pede `docs/usage.md`, hook, CI ou regra pede `TESTING.md`. Não mudou nada para quem usa? Diga na mensagem: `Argos-Allow: together/changelog - <motivo>`.
- O README só apresenta. Comandos e opções vão em `docs/usage.md`, detalhes internos em `docs/architecture.md`, testes em `TESTING.md`.
- Commits no padrão `feat(probe): ...`, em português.
- Publicar no npm exige confirmação do dono: a tag `v*` dispara o `release.yml`.
