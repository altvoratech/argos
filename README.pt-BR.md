<p align="center">
  <img src="docs/argos.svg" alt="Argos" width="100%">
</p>

<p align="center">
  <strong>Vigia enquanto você dorme e pergunta antes que o agente aja</strong><br>
  Vigia o seu projeto e a sua máquina, confere o que entra no repositório e responde aos agentes de programação.
</p>

<p align="center"><a href="README.md">English</a> · <strong>Português</strong></p>

<p align="center">
  <a href="#instalação">Instalação</a> ·
  <a href="docs/usage.md">Guia de uso</a> ·
  <a href="docs/architecture.md">Arquitetura</a> ·
  <a href="TESTING.md">Testes</a> ·
  <a href="docs/roadmap.md">Roteiro</a> ·
  <a href="CHANGELOG.md">Mudanças</a>
</p>

O **Argos** é um binário só, com um arquivo de regras, o `argos.toml`. Vigia disco, serviços, Postgres e filas de jobs, acha segredos e regras quebradas antes do commit ou do push, e diz não ao agente quando você disse não.

```text
$ argos check
✓ ok        disk/root      / is 60% full, 96 GB free
✓ ok        http/api       answered in 42ms
! warning   postgres/main  2 transactions left open for more than 1m
✗ critical  jobs/queue     import failed 3 times in a row
```

## O que ele faz

- **Disco:** percebe a velocidade com que o espaço acaba, não só quanto resta, e diz quem está gravando.
- **Serviços:** confere se um endereço responde, com novas tentativas para que uma requisição perdida não vire queda.
- **Postgres:** conexões em uso, transações esquecidas, consultas lentas, espera por lock e tamanho.
- **Filas em tabela:** jobs travados e falhas seguidas, com a tabela e as colunas que você escolher.
- **Memória:** registra cada problema como um episódio. Na próxima vez, o aviso conta como terminou antes:

```text
! app: WARNING disk/root: / will be full in 3m2s: losing 170 MB/s, 31 GB free.
  Writing now: systemd-coredump (1.4 GB). systemd-coredump did this 2 times before:
  it took up to 32 GB and gave back 100%. That does not fit in this disk now
```

- **Repositório:** acha segredos e regras quebradas antes do commit ou do push, lendo o conteúdo do Git:

```text
$ argos verify
✗ secrets/github-pat  src/api.ts:12
    looks like a secret. If it is real, replace it even after removing it from here.
✗ together/theme-css  themes/dark.ts
    changed without theme.generated.css. Run: npm run tokens
```

- **Agentes:** depois de ligados, consultam o Argos antes de cada ação. Ele recusa mudanças depois de um "não execute mudanças" e a leitura de segredos, e pergunta a você antes de comandos destrutivos. Depois, outro modelo pode julgar o trabalho, com citações que o Argos confere:

```text
Argos (create/services): New files here need the permission of the user. Reuse a service that exists.
Allow this action?
  ❯ No
    Yes, only this time
```

O Argos não encerra programas, não reinicia serviços, não altera bancos nem edita seus arquivos. Só pode recusar um commit, um push e uma ação de um agente que você ligou a ele. Quando não consegue medir algo, diz `unknown`, nunca `ok`.

## Instalação

Como dependência de desenvolvimento do projeto:

```sh
npm install --save-dev @altvoratech/argos
```

O npm baixa só o binário do seu sistema: Linux ou macOS, em x64 ou arm64.

### Compilar do código

É preciso ter Go 1.26 ou mais novo.

```sh
git clone https://github.com/altvoratech/argos.git
cd argos
git config core.hooksPath .githooks
sh scripts/check.sh .
go build -o "$HOME/.local/bin/argos" ./cmd/argos
```

Os hooks fazem o Argos conferir todo commit que você envia. O [TESTING.md](TESTING.md), em inglês, explica cada checagem.

## Primeiros passos

Na raiz do projeto:

```sh
argos init     # cria o argos.toml
argos check    # mede tudo uma vez
argos verify   # confere o que está no stage
```

Escolha no `argos.toml` o que proteger:

```toml
version = 1

[notify]
webhook_env = "ARGOS_WEBHOOK"
format = "discord"

[[disk]]
name = "root"
path = "/"

[[http]]
name = "api"
url = "https://api.example.com/health"

[[postgres]]
name = "main"
url_env = "DATABASE_URL"

[[jobs]]
name = "queue"
url_env = "DATABASE_URL"
table = "job_runs"
kind = "kind"

[verify]

[[verify.forbid]]
name = "no-debugger"
files = ["src/**/*.ts"]
pattern = '\bdebugger\b'
message = "Remove it before committing."

[[verify.command]]
name = "tests"
run = "npm test"
on = ["push"]
```

Endereços com senha ficam em variáveis de ambiente. O arquivo pode ir para o Git.

## Onde usar

| Onde | Comando |
|---|---|
| Terminal, scripts e CI | `argos check` sai com 0 ok, 1 aviso, 2 crítico, 3 desconhecido |
| Hooks do Git e CI | `argos verify` barra commit ou push com segredos ou regras quebradas |
| Terminal e agentes | `argos impact` mostra quais páginas e áreas uma mudança atinge |
| Antes de um agente agir | `argos connect claude` ou `argos connect omp` faz ele perguntar primeiro |
| Depois de uma sessão com um agente | `argos judge` diz o que foi feito sem a sua autorização, `argos requests` lista o que você pediu, e `argos context` mede a janela dele |
| Cron | `argos check --notify` avisa uma vez por problema |
| Sua máquina ou um servidor | `argos watch` vigia sem parar e pega em segundos um disco enchendo |

`argos help <comando>` mostra as opções. O [guia de uso](docs/usage.md), em inglês, traz todas as configurações, o serviço do systemd e os limites de cada checagem.

## Licença

[MIT](LICENSE)
