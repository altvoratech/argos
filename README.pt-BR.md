<p align="center">
  <img src="docs/argos.svg" alt="Argos" width="100%">
</p>

<p align="center">
  <strong>Regras do projeto para o Git e os agentes de programação</strong><br>
  Você escolhe as regras. O Argos confere commits, pushes e ações dos agentes conectados.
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

O **Argos** confere mudanças antes que entrem no Git e ações antes que um agente conectado as execute. Conecte o agente uma vez para sua conta ou apenas em um repositório. As proteções básicas dos agentes funcionam sem configuração. Cada projeto pode acrescentar regras no `argos.toml`.

Comece com `argos project` para este repositório ou `argos user` para os hooks da conta. Depois de uma migração, use `argos project update` para [revisar regras e arquivar skills](docs/usage.md#reviewing-a-project-after-a-migration).

## O que ele confere

**Documentação:** [encontre referências quebradas e documentos afetados por uma mudança](docs/usage.md#argos-docs). Se quiser, compartilhe com o próximo agente um guia do projeto, as mudanças recentes e as decisões que você confirmar. O Souei pode acrescentar o impacto nas dependências e a comparação entre análises anteriores.

**Git:** no commit, o Argos lê o conteúdo do stage. No push, confere cada commit que vai sair. Mostra a regra e o arquivo sem revelar segredos.

```text
$ argos verify
✗ secrets/github-pat  src/api.ts:12
    looks like a secret. If it is real, replace it even after removing it from here.
✗ together/theme-css  themes/dark.ts
    changed without theme.generated.css. Run: npm run tokens
```

**Agentes conectados:** o Argos permite edições de rotina, recusa a leitura de segredos e pede sua aprovação antes de ações destrutivas. Use `argos project readonly on` para bloquear mudanças em todas as sessões, mesmo quando o agente não envia as mensagens do usuário.

```text
Argos #1 · main agent · write
Argos [global] (create/services): New files here need the permission of the user. Reuse a service that exists. [src/services/api.ts]
Session: create/services in src/services/ only (no subfolders).
Allow this action?
  ❯ No
    Yes, only this time
    Yes, for this session
```

Nesse exemplo, `[global]` indica que o hook da sua conta aplicou uma **regra do projeto**. Um hook instalado só neste repositório mostra `[project]`. Veja [como identificar o hook ativo](docs/usage.md#identifying-the-active-hook), atualizar versões antigas e resolver duplicidades.

Uma aprovação única não autoriza a próxima ação. A [aprovação por sessão no OMP](docs/usage.md#approval-in-oh-my-pi) vale só para a regra de criação e a pasta exibidas. O Argos não é uma sandbox: não vê comandos executados fora dos agentes conectados e dos hooks do Git.

As verificações nativas do `verify` nunca editam arquivos nem os adicionam ao stage. Revise as entradas `[[verify.command]]` e os scripts que elas chamam antes de rodar `verify` ou ativar os hooks do Git. Eles rodam na raiz do projeto com suas permissões e podem alterar arquivos ou o stage.

## Instalação

Para testar mudanças ainda não publicadas, [compile o código](#compilar-do-código). Para uma versão publicada, instale a CLI pelo npm. **Instalar a CLI não conecta agentes nem altera os hooks do Git.**

```sh
npm install --global @altvoratech/argos
argos doctor --user
```

Para proteger vários projetos, rode `argos user setup` no seu terminal. Escolha Claude Code, Oh My Pi, Pi, Antigravity CLI ou OpenCode v2, revise os arquivos e confirme. Enter pula cada opção. Reinicie os agentes escolhidos. Se preferir conectar o agente em um único repositório, use `argos project setup agents` nele. Confira a [cobertura e os limites](docs/usage.md#antigravity-cli-and-opencode-v2) antes de confiar na proteção dos subagentes.

Para equipes ou CI, você também pode fixar a versão do Argos como **dependência de desenvolvimento**. Versione `package.json` e `package-lock.json` para que todos usem a mesma versão. Não é preciso instalar o Argos globalmente nem ter Go.

```sh
npm install --save-dev @altvoratech/argos
./node_modules/.bin/argos --version
```

O Argos oferece suporte por enquanto a **Linux x64 e arm64**. O pacote npm requer Node.js 18+ e seleciona o binário nativo. Mantenha as dependências opcionais habilitadas. As verificações do repositório precisam do Git 2.35+.

Para experimentar a CLI uma vez: `npx @altvoratech/argos --version`. O pacote npm `argos`, sem o escopo, é de outro projeto. Antes de remover a CLI, desconecte as [integrações de agentes](docs/usage.md#agent-integrations) e os hooks do Git.

### Compilar do código

É preciso ter Go 1.26 ou mais novo.

```sh
git clone https://github.com/altvoratech/argos.git
cd argos
git config core.hooksPath .githooks
sh scripts/check.sh .
go build -o "$HOME/.local/bin/argos" ./cmd/argos
```

O passo `git config` ativa as verificações do Git apenas neste repositório. Ele não afeta seus outros projetos. Confira se `$HOME/.local/bin` está no `PATH`. O [TESTING.md](TESTING.md), em inglês, explica cada checagem.

## Primeiros passos

Para regras específicas do projeto, rode na raiz do Git. Se a instalação for local pelo npm, substitua `argos` por `./node_modules/.bin/argos`.

```sh
argos init     # cria o argos.toml
argos doctor   # confere a instalação e a configuração
argos verify   # confere o que está no stage
```

Veja exemplos de scripts, hooks, CI e soluções de problemas no [guia de uso](docs/usage.md).

O [Souei](https://github.com/altvoratech/souei) é opcional. Para conferir as importações, use `argos init --souei` no lugar de `argos init` ou defina `structure = true` em `[verify]` num projeto existente. Instale o Souei separadamente.

A [configuração guiada](docs/usage.md#argos-setup) permite escolher skills, Souei e conexões de agentes. `argos setup hooks` propõe verificações do Git para commits e pushes. `argos setup ci` propõe um fluxo do GitHub Actions para projetos npm. Revise as alterações antes de salvar.

Escolha no `argos.toml` o que proteger:

```toml
version = 1

[verify]
links = true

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

Versione as regras com o projeto. Para aplicá-las automaticamente, configure os [hooks do Git](docs/usage.md#git-hooks) e a CI.

## Onde usar

| Onde | Comando |
|---|---|
| Hooks do Git e CI | `argos verify` confere commits e pushes pelas regras do projeto |
| Terminal e agentes | `argos impact` mostra páginas e áreas afetadas com o Souei |
| Antes de um agente agir | `argos setup agents` para um projeto, `argos setup --user` para todos os projetos |
| Depois de atualizar o Argos | `argos update` para os hooks de agentes e o guia existentes no projeto, `argos update --user` para os hooks do usuário |
| Depois de mudar as regras | `argos skill update` atualiza só o guia opcional do projeto |

`argos help <comando>` mostra as opções.

## Implementações futuras

A prioridade é [validar a proteção do projeto](docs/roadmap.md#current-focus-protecting-a-project) antes de ampliar o monitoramento de infraestrutura, as notificações e a análise de sessões de IA. Os comandos existentes continuam disponíveis no [guia de uso](docs/usage.md).

## Licença

[MIT](LICENSE)
