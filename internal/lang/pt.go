package lang

// portuguese maps the English text to its translation. Values keep their order. In a finished
// message, %v holds another message and is translated too; %s is a name or a path and is not.
// Commands, options, keys of argos.toml and names of rules are never translated.
//
// Keep a blank line between entries: versions of gofmt disagree about aligning long columns.
var portuguese = map[string]string{
	// Parts of composed messages.
	"%v; %v": "%v; %v",

	"%s · %v": "%s · %v",

	"%s: %v": "%s: %v",

	// Levels and states.
	"error": "erro",

	"warning": "aviso",

	"critical": "crítico",

	"unknown": "desconhecido",

	"user": "usuário",

	"project": "projeto",

	"Not installed": "Não instalado",

	"Up to date": "Em dia",

	"Update available": "Atualização disponível",

	"Manual review required": "Precisa de revisão manual",

	"on PATH": "no PATH",

	"not on PATH": "fora do PATH",

	"not scanned": "não mapeado",

	"outdated or incomplete": "desatualizado ou incompleto",

	"current": "em dia",

	"%s: installed": "%s: instalado",

	"%s: missing": "%s: faltando",

	"%s: custom": "%s: personalizado",

	"%s: not executable": "%s: sem permissão de execução",

	"interrupted": "interrompido",

	// What the guard refuses or asks.
	"This file holds secrets, and what is read goes to the model.": "Este arquivo guarda segredos, e o que é lido vai para o modelo.",

	"Only the user changes what Argos uses to protect the project.": "Só você pode mudar o que o Argos usa para proteger o projeto.",

	"Only the user changes protected agent rules, hooks and required skills.": "Só você pode mudar as regras, os hooks e as skills exigidas.",

	"Only the user changes Argos session logs.": "Só você pode mudar os registros de sessão do Argos.",

	"Only the user changes agent protection hooks.": "Só você pode mudar os hooks que protegem os agentes.",

	"Only the user gives permissions, in another terminal.": "Só você dá permissões, em outro terminal.",

	"Only agent hooks may send events to Argos.": "Só os hooks dos agentes podem enviar eventos ao Argos.",

	"Only the user restores project rules and skills in a separate terminal.": "Só você restaura as regras e as skills do projeto, em outro terminal.",

	"Only the user applies project rules in a separate terminal.": "Só você aplica as regras do projeto, em outro terminal.",

	"Only the user runs setup or manages agent integrations in a separate terminal.": "Só você roda o setup ou mexe nas integrações dos agentes, em outro terminal.",

	"Only the user records project decisions in a separate terminal.": "Só você registra as decisões do projeto, em outro terminal.",

	"Only the user runs guided setup in a separate terminal.": "Só você roda o setup guiado, em outro terminal.",

	"Agents do not run commands as another user. Ask the user to run it.": "Agentes não rodam comandos como outro usuário. Peça para o usuário rodar.",

	"Agents do not change the data of Git, installed packages or files with secrets.": "Agentes não mudam os dados do Git, os pacotes instalados nem arquivos com segredos.",

	"This changes the project's skill instructions.": "Isto muda as instruções das skills do projeto.",

	"This file keeps the rules of the project running.": "Este arquivo mantém as regras do projeto funcionando.",

	"This is outside of the project.": "Isto fica fora do projeto.",

	"The target project is read-only.": "O projeto de destino está em modo somente leitura.",

	"The user asked for no changes.": "O usuário pediu para não mudar nada.",

	"Finish without it and say what you would do.": "Termine sem isso e diga o que você faria.",

	"This writes to a file.": "Isto grava em um arquivo.",

	"This deletes a file.": "Isto apaga um arquivo.",

	"This deletes files that are in Git.": "Isto apaga arquivos que estão no Git.",

	"Git has no copy of what this deletes.": "O Git não tem cópia do que isto apaga.",

	"This file is generated. Run instead: npm run %s": "Este arquivo é gerado. Em vez disso, rode: npm run %s",

	"New files here need the permission of the user.": "Arquivos novos aqui precisam da sua permissão.",

	"This action is forbidden by the project.": "O projeto proíbe esta ação.",

	"Argos cannot verify the proposed content against this project rule.": "O Argos não consegue conferir o conteúdo proposto com esta regra do projeto.",

	"Argos cannot check the directory against project deletion rules.": "O Argos não consegue conferir a pasta com as regras de exclusão do projeto.",

	"The rules of this project could not be read.": "Não deu para ler as regras deste projeto.",

	"This tool of an external server changes something.": "Esta ferramenta de um servidor externo muda alguma coisa.",

	"Argos does not know whether this tool changes something.": "O Argos não sabe se esta ferramenta muda alguma coisa.",

	"Argos does not know whether this command changes something.": "O Argos não sabe se este comando muda alguma coisa.",

	"The command cannot be known in advance. Write its name.": "Não dá para saber o comando antes de rodar. Escreva o nome dele.",

	"The path cannot be known in advance. Write it without variables or wildcards.": "Não dá para saber o caminho antes de rodar. Escreva sem variáveis nem curingas.",

	"Paths that come from xargs cannot be verified. Write each one.": "Não dá para conferir caminhos que vêm do xargs. Escreva cada um.",

	"The repository or the Git command cannot be known in advance. Write both.": "Não dá para saber o repositório ou o comando do Git antes de rodar. Escreva os dois.",

	"Argos could not verify this action. Write it in a simpler way, with explicit paths.": "O Argos não conseguiu conferir esta ação. Escreva de um jeito mais simples, com caminhos explícitos.",

	"Write the destination last, instead of in -t.": "Escreva o destino no fim, em vez de usar -t.",

	"This search shows files with secrets. Leave them out, such as with --exclude='.env*' or -g '!.env*'.": "Esta busca mostra arquivos com segredos. Deixe todos de fora, por exemplo com --exclude='.env*' ou -g '!.env*'.",

	"The script may change files or run commands that Argos cannot verify.": "O script pode mudar arquivos ou rodar comandos que o Argos não consegue conferir.",

	"The program cannot be known in advance.": "Não dá para saber o programa antes de rodar.",

	"This program may %v. Argos cannot verify all targets.": "Este programa pode %v. O Argos não consegue conferir todos os alvos.",

	"delete files": "apagar arquivos",

	"delete files and run other commands": "apagar arquivos e rodar outros comandos",

	"delete files and write to an unknown path": "apagar arquivos e gravar em um caminho desconhecido",

	"run other commands and write to an unknown path": "rodar outros comandos e gravar em um caminho desconhecido",

	"delete files and run other commands and write to an unknown path": "apagar arquivos, rodar outros comandos e gravar em um caminho desconhecido",

	"find runs a shell for each path.": "O find abre um shell para cada caminho.",

	"run other commands": "rodar outros comandos",

	"write to an unknown path": "gravar em um caminho desconhecido",

	"A patch may create, change or remove any file.": "Um patch pode criar, mudar ou apagar qualquer arquivo.",

	"An archive may create or replace any file.": "Um arquivo compactado pode criar ou substituir qualquer arquivo.",

	"Argos cannot verify what this command does.": "O Argos não consegue conferir o que este comando faz.",

	"Argos cannot read what PowerShell, cmd and Windows system tools do. Review the command.": "O Argos não consegue ler o que PowerShell, cmd e ferramentas do Windows fazem. Confira o comando.",

	"Cannot verify Windows shell effects in read-only mode.": "Em modo somente leitura, não dá para conferir o que o terminal do Windows faz.",

	"Review this Windows shell command before allowing it.": "Confira este comando do terminal do Windows antes de permitir.",

	"Cannot verify this operation in read-only mode.": "Em modo somente leitura, não dá para conferir esta operação.",

	"Argos cannot verify the effects of this tool. Review the action before allowing it.": "O Argos não consegue conferir os efeitos desta ferramenta. Confira a ação antes de permitir.",

	"This lets every user of the computer write.": "Isto deixa qualquer usuário do computador gravar.",

	"This cannot be undone.": "Isto não pode ser desfeito.",

	"This publishes something.": "Isto publica alguma coisa.",

	"This publishes commits.": "Isto publica commits.",

	"This records changes.": "Isto registra mudanças.",

	"This records or publishes changes.": "Isto registra ou publica mudanças.",

	"This rewrites the last commit.": "Isto reescreve o último commit.",

	"This commits every change of the project, and not only what was prepared.": "Isto faz commit de todas as mudanças do projeto, e não só do que foi preparado.",

	"This can erase the commits of others. Use --force-with-lease.": "Isto pode apagar commits de outras pessoas. Use --force-with-lease.",

	"Run Git without skipping the hooks of the project.": "Rode o Git sem pular os hooks do projeto.",

	"Run each of these Git commands in a call of its own, so that the user can answer about each one.": "Rode cada um destes comandos do Git em uma chamada separada, para o usuário responder sobre cada um.",

	"Git may throw away changes that are not in a commit.": "O Git pode descartar mudanças que não estão em um commit.",

	"Argos could not verify this action.": "O Argos não conseguiu conferir esta ação.",

	"could not verify this action:": "não conseguiu conferir esta ação:",

	"could not verify this OpenCode action.": "não conseguiu conferir esta ação do OpenCode.",

	"Argos cannot locate its state directory.": "O Argos não encontra a própria pasta de estado.",

	"The agent wants to read %q.": "O agente quer ler %q.",

	"The agent wants to write %q.": "O agente quer gravar %q.",

	"The agent wants to read %q and access other targets.": "O agente quer ler %q e acessar outros alvos.",

	"The agent wants to write %q and access other targets.": "O agente quer gravar %q e acessar outros alvos.",

	"Skill %s: %v": "Skill %s: %v",

	"Approval covers only this action and does not count as a read.": "A aprovação vale só para esta ação e não conta como leitura.",

	"Argos could not check the project context.": "O Argos não conseguiu conferir o contexto do projeto.",

	"Run argos docs status and ask the user to resolve the error.": "Rode argos docs status e peça para o usuário resolver o erro.",

	"Project context is missing or stale.": "O contexto do projeto está faltando ou desatualizado.",

	"Run argos docs status.": "Rode argos docs status.",

	"Ask the user to refresh it with argos skill update --scan, then reread the required skill.": "Peça para o usuário atualizar com argos skill update --scan e releia a skill exigida.",

	"Project skill %s is missing or invalid.": "A skill %s do projeto está faltando ou é inválida.",

	"Run argos doctor and ask the user to restore the skill before retrying.": "Rode argos doctor e peça para o usuário restaurar a skill antes de tentar de novo.",

	"No current full read of %s is recorded for this agent.": "Não há uma leitura completa e atual de %s registrada para este agente.",

	"Read the entire %s with the Read tool in this session before the next matching action.": "Leia %s inteiro com a ferramenta de leitura, nesta sessão, antes da próxima ação deste tipo.",

	"Cannot verify this session's skill reads. Ask the user to check the Argos state directory.": "Não dá para conferir as leituras de skill desta sessão. Peça para o usuário verificar a pasta de estado do Argos.",

	// argos project.
	"PROJECT —": "PROJETO —",

	"No project rules yet. Start here: argos project setup (or preview rules: argos project rules)": "Este projeto ainda não tem regras. Comece por: argos project setup (ou veja sugestões: argos project rules)",

	"Rules: local argos.toml. Static checks use Git; commands run on working files.": "Regras: argos.toml deste projeto. As conferências leem do Git; os comandos rodam nos arquivos da pasta.",

	"Your local rules are not fully staged. Review argos.toml before sharing them.": "As suas regras têm mudanças fora do stage. Confira o argos.toml antes de compartilhar.",

	"Skills: %d installed. Project context: %s.": "Skills: %d instaladas. Contexto do projeto: %s.",

	"Review: the Argos guide differs from the saved rules.": "Revisar: o guia do Argos está diferente das regras salvas.",

	"No Argos guide. To create one: argos project setup skills": "Sem guia do Argos. Para criar: argos project setup skills",

	"Git rules:": "Regras do Git:",

	"  %s: %s on %s requires %s": "  %s: %s em %s exige %s",

	"Skill read checks: off": "Leitura obrigatória de skills: desligada",

	"Souei (optional):": "Souei (opcional):",

	"Souei (required):": "Souei (exigido):",

	"Git hook:": "Hook do Git:",

	"Install missing Git hooks with: argos project setup hooks": "Instale os hooks do Git que faltam com: argos project setup hooks",

	"Git hooks: %s may be generated by Husky; integrate Argos manually in %s and %s": "Hooks do Git: %s pode ter sido gerado pelo Husky; ligue o Argos manualmente em %s e %s",

	"Git hooks: cannot inspect the active directory; check core.hooksPath and the Argos installation": "Hooks do Git: não deu para ler a pasta ativa; confira core.hooksPath e a instalação do Argos",

	"GitHub Actions: cannot inspect": "GitHub Actions: não deu para ler",

	"GitHub Actions: not configured": "GitHub Actions: não configurado",

	"GitHub Actions: not configured (%v)": "GitHub Actions: não configurado (%v)",

	"GitHub Actions: not configured (optional: argos project setup ci)": "GitHub Actions: não configurado (opcional: argos project setup ci)",

	"GitHub Actions: no Argos workflow (automatic setup requires a locked npm project)": "GitHub Actions: sem workflow do Argos (a configuração automática exige um projeto npm com lockfile)",

	"present (not validated)": "presente (não validado)",

	"Rule suggestions: %d available (preview: argos project rules)": "Sugestões de regras: %d (veja com: argos project rules)",

	"Unconfigured skills: %s": "Skills sem configuração: %s",

	"Review:": "Revisar:",

	"Allow in verify.root: %s": "Permitir em verify.root: %s",

	"Remove absent entry from verify.root: %s": "Tirar de verify.root o que não existe mais: %s",

	"Remove missing skill from requirements: %s": "Tirar das exigências a skill que não existe: %s",

	"Review rules, archive skills and sync guides: argos project update": "Revisar regras, arquivar skills e atualizar guias: argos project update",

	"Check staged files: argos project verify   Account hooks: argos user": "Conferir o que está no stage: argos project verify   Hooks da conta: argos user",

	"Souei was not found, and the rules about the structure need it. Run: %s": "O Souei não foi encontrado, e as regras de estrutura precisam dele. Rode: %s",

	// argos user and argos doctor.
	"Account hooks only. For rules and skills: argos project": "Só os hooks da sua conta. Para regras e skills: argos project",

	"Install: argos user setup   Refresh: argos user update   Remove: argos user uninstall": "Instalar: argos user setup   Atualizar: argos user update   Remover: argos user uninstall",

	"User agent integrations (all projects). Project hooks shown for comparison only.": "Integrações dos agentes na sua conta (todos os projetos). Os hooks do projeto aparecem só para comparar.",

	"optional monitoring config:": "opcional configuração de monitoramento:",

	"(separate from account hooks)": "(separada dos hooks da conta)",

	"Review available updates with: argos user update": "Veja as atualizações disponíveis com: argos user update",

	"optional Git:": "opcional Git:",

	"optional Project context:": "opcional Contexto do projeto:",

	"optional Git hook:": "opcional Hook do Git:",

	"optional Git hooks: cannot inspect the active directory; check core.hooksPath and the Argos installation": "opcional Hooks do Git: não deu para ler a pasta ativa; confira core.hooksPath e a instalação do Argos",

	"optional GitHub Actions:": "opcional GitHub Actions:",

	"optional Project hooks: cannot inspect project agent integrations": "opcional Hooks do projeto: não deu para ler as integrações dos agentes",

	"optional %s: %s; %s": "opcional %s: %s; %s",

	"no Argos hook detected": "nenhum hook do Argos encontrado",

	"Argos hook:": "hook do Argos:",

	"File detection does not verify runtime activation.": "Encontrar o arquivo não prova que o hook está ativo na sessão.",

	"Antigravity CLI (agy 1.6.4): runtime hook failures can fail open and let actions run.": "Antigravity CLI (agy 1.6.4): se o hook falhar, a ação pode rodar mesmo assim.",

	"OpenCode v2 only: checks require the plugin to load and receive the tool event.": "Só OpenCode v2: a conferência depende de o plugin carregar e receber o evento da ferramenta.",

	"Warning: both project and user hooks for %s may cause duplicate prompts. Run argos project setup agents to review removing the project hook. The global hook reads project rules.": "Aviso: o hook do projeto e o da conta para %s podem perguntar duas vezes. Rode argos project setup agents para revisar a remoção do hook do projeto. O hook global já lê as regras do projeto.",

	"Refresh outdated project hooks with: argos project update --hooks": "Atualize os hooks antigos do projeto com: argos project update --hooks",

	"Warning: verify.root excludes %s. Before adding %s under a new root, keep it local or review the policy. No rules were changed for this file.": "Aviso: verify.root não permite %s. Antes de adicionar %s, deixe o arquivo só na sua máquina ou reveja a regra. Nenhuma regra mudou por causa deste arquivo.",

	"Config": "Configuração",

	"Config (user monitoring fallback)": "Configuração (monitoramento do usuário, por falta de outra)",

	"Environment": "Variáveis",

	"State": "Estado",

	"Project context": "Contexto do projeto",

	"cannot locate executable": "não encontrei o executável",

	"project argos.toml must be a regular file, not a link or directory": "o argos.toml do projeto precisa ser um arquivo comum, não um link nem uma pasta",

	"invalid or unreadable file; check it with argos project validate": "arquivo inválido ou ilegível; confira com argos project validate",

	"invalid or unreadable file; check it with argos validate": "arquivo inválido ou ilegível; confira com argos validate",

	"no project argos.toml found; run argos project setup": "o projeto não tem argos.toml; rode argos project setup",

	"cannot inspect project argos.toml": "não deu para ler o argos.toml do projeto",

	"no argos.toml found; run argos init or choose --config FILE": "nenhum argos.toml encontrado; rode argos init ou escolha um com --config ARQUIVO",

	"%s (verify needs 2.35 or newer)": "%s (o verify precisa do 2.35 ou mais novo)",

	"not found or cannot run": "não encontrado ou não roda",

	"unknown version": "versão desconhecida",

	"missing or invalid: %s": "faltando ou inválidas: %s",

	"required variables set": "as variáveis exigidas estão definidas",

	"notify-send not found on PATH": "notify-send não está no PATH",

	"notify-send on PATH": "notify-send está no PATH",

	"missing or invalid project SKILL.md": "SKILL.md do projeto faltando ou inválido",

	"cannot inspect project context; see: argos docs status": "não deu para ler o contexto do projeto; veja: argos docs status",

	"outdated or incomplete; run: argos project update": "desatualizado ou incompleto; rode: argos project update",

	"not scanned; run: argos project update": "não mapeado; rode: argos project update",

	"cannot choose a directory; use --state DIR": "não deu para escolher uma pasta; use --state PASTA",

	"cannot access a writable directory for %s": "sem uma pasta com permissão de gravação para %s",

	"writable: %s": "dá para gravar em: %s",

	"%s (not created; writable ancestor: %s)": "%s (ainda não existe; dá para gravar em: %s)",

	"doctor found unmet requirements": "o doctor encontrou requisitos não atendidos",

	"doctor takes no positional arguments": "o doctor não aceita argumentos soltos",

	// argos check, episodes and validate.
	"%s is %.0f%% full, %s free": "%s está %.0f%% cheio, com %s livres",

	"%s will be full in %s: losing %s/s, %s free": "%s vai encher em %s: perde %s/s, com %s livres",

	"%s has used %.0f%% of its inodes": "%s usou %.0f%% dos inodes",

	"cannot measure %s: %v": "não deu para medir %s: %v",

	"cannot measure: %v": "não deu para medir: %v",

	"cannot connect: %v": "não deu para conectar: %v",

	"invalid disk capacity": "capacidade de disco inválida",

	"slow: answered in %s": "lento: respondeu em %s",

	"answered in %s": "respondeu em %s",

	"answered in %s, on attempt %d": "respondeu em %s, na tentativa %d",

	"check interrupted": "conferência interrompida",

	"%v (%d attempts)": "%v (%d tentativas)",

	"invalid address": "endereço inválido",

	"invalid database address": "endereço de banco inválido",

	"timed out": "tempo esgotado",

	"host not found": "host não encontrado",

	"%d %s running for up to %s": "%d %s rodando há até %s",

	"%d %s running without a start time": "%d %s rodando sem hora de início",

	"%s failed %d times in a row": "%s falhou %d vezes seguidas",

	"%d running": "%d rodando",

	"%d of %d connections in use": "%d de %d conexões em uso",

	"%d of %d connections of this user in use": "%d de %d conexões deste usuário em uso",

	"%d of %d connections of this database in use": "%d de %d conexões deste banco em uso",

	"%d sessions waiting for a lock for more than %s": "%d sessões esperando um lock há mais de %s",

	"%d transactions left open for more than %s": "%d transações abertas há mais de %s",

	"%d queries running for more than %s": "%d consultas rodando há mais de %s",

	"%s of %s used": "%s de %s usados",

	"%v (%d sessions of other users cannot be inspected; grant pg_read_all_stats)": "%v (não dá para ver %d sessões de outros usuários; conceda pg_read_all_stats)",

	"still open": "ainda aberto",

	"written by": "gravado por",

	"took %s and gave back %.0f%%": "ocupou %s e devolveu %.0f%%",

	"No episodes yet. They are recorded by: argos watch  or  argos check --notify": "Nenhum episódio ainda. Quem registra é: argos watch  ou  argos check --notify",

	"Created %s. Check the root disk with: argos check --config %q": "Criei %s. Confira o disco com: argos check --config %q",

	"%s is valid: %s": "%s é válido: %s",

	"Watching %s: %d checks from %s": "Vigiando %s: %d conferências de %s",

	"nothing to watch in %s. Add [[disk]], [[http]], [[postgres]] or [[jobs]]": "nada para vigiar em %s. Adicione [[disk]], [[http]], [[postgres]] ou [[jobs]]",

	"no check named %q. There are: %s": "não existe conferência chamada %q. Existem: %s",

	// argos verify.
	"✓ verified: %s": "✓ conferido: %s",

	"running %s": "rodando %s",

	"Commands were not run because of the problems found.": "Os comandos não rodaram por causa dos problemas encontrados.",

	"did not finish in %s": "não terminou em %s",

	"exit code %d": "código de saída %d",

	"is not in the list of what the root of the project may have. Move it to a folder, or add it to verify.root": "não está na lista do que a raiz do projeto pode ter. Mova para uma pasta ou adicione em verify.root",

	"must exist in the repository": "precisa existir no repositório",

	"links to %s, which is not in the repository": "aponta para %s, que não está no repositório",

	"%s: %d files match %s, and at least two are needed": "%s: %d arquivos combinam com %s, e são precisos pelo menos dois",

	"is not a valid JSON object: %s": "não é um objeto JSON válido: %s",

	"this kind of file holds secrets. Remove it with: git rm --cached, and add it to .gitignore": "este tipo de arquivo guarda segredos. Remova com: git rm --cached, e adicione ao .gitignore",

	"looks like a secret. If it is real, replace it even after removing it from here. If not, end the line with a comment: gitleaks:allow": "parece um segredo. Se for de verdade, troque o segredo mesmo depois de tirar daqui. Se não for, termine a linha com um comentário: gitleaks:allow",

	"must be in %s.": "precisa ficar em %s.",

	"imports %s, which does not exist": "importa %s, que não existe",

	"nobody imports it. Remove it, use it or list it in entry_points": "ninguém importa este arquivo. Remova, use ou liste em entry_points",

	"nobody imports it any more. Remove it, use it or list it in entry_points": "ninguém mais importa este arquivo. Remova, use ou liste em entry_points",

	"depends on itself: %s": "depende de si mesmo: %s",

	"%s does not define %s.": "%s não define %s.",

	"%s points to %s. Only %s may be used here": "%s aponta para %s. Aqui só pode usar %s",

	"cannot read the host of the address": "não deu para ler o host do endereço",

	"the address uses hostaddr, which replaces the host in some programs": "o endereço usa hostaddr, que troca o host em alguns programas",

	"changed without %s.": "mudou sem %s.",

	"already in the repository and cannot change.": "já está no repositório e não pode mudar.",

	"no rule named %q. There are: %s": "não existe regra chamada %q. Existem: %s",

	"use only one of --staged, --message, --push, --range and --all": "use só um entre --staged, --message, --push, --range e --all",

	"--push reads what Git sends to a pre-push hook. To check commits by hand, use --range": "--push lê o que o Git manda para o hook pre-push. Para conferir commits na mão, use --range",

	"%s is not in this repository. Create one with: argos init": "%s não está neste repositório. Crie um com: argos init",

	"invalid range %q: use base..tip": "intervalo inválido %q: use base..ponta",

	// Permissions.
	"No permission is valid in this project.": "Nenhuma permissão vale neste projeto.",

	"%s  until %s": "%s  até %s",

	"Permission ended.": "Permissão encerrada.",

	"%s allowed until %s. To end it earlier: argos allow %s --end": "%s liberado até %s. Para encerrar antes: argos allow %s --end",

	"Read-only is on": "O modo somente leitura está ligado",

	"Read-only is off": "O modo somente leitura está desligado",

	"Agents cannot change %s until: argos readonly off": "Os agentes não podem mudar %s até você rodar: argos readonly off",

	"Created %s. It works in the next session of the agent.": "Criei %s. Passa a valer na próxima sessão do agente.",

	"use: argos readonly on  or  argos readonly off": "use: argos readonly on  ou  argos readonly off",

	// Common errors.
	"no %s found here or in the project above. Create one with: argos init": "nenhum %s aqui nem no projeto acima. Crie um com: argos init",

	"no project %s found. Create one with: argos init --skill": "o projeto não tem %s. Crie um com: argos init --skill",

	"no [verify] table in %s. Add one, even if empty, to look for secrets": "falta a tabela [verify] em %s. Adicione uma, mesmo vazia, para procurar segredos",

	"unknown keys: %s": "chaves desconhecidas: %s",

	"version must be 1": "version precisa ser 1",

	"the variable %s is not set": "a variável %s não está definida",

	"%s already exists": "%s já existe",

	"unknown command %q. See: argos help": "não existe o comando %q. Veja: argos help",

	"unknown help topic %q. See: argos help": "não existe ajuda sobre %q. Veja: argos help",

	"unknown project command. See: argos help project": "esse comando de projeto não existe. Veja: argos help project",

	"user commands manage only account integrations. See: argos help user": "os comandos de user só cuidam das integrações da conta. Veja: argos help user",

	"the %s command already fixes the scope; omit %s": "o comando %s já define o escopo; tire %s",

	"the project command already fixes the scope; omit --config": "o comando project já define o escopo; tire --config",

	"the project command already fixes the scope; omit --user": "o comando project já define o escopo; tire --user",

	"init takes no positional arguments. See: argos help init": "o init não aceita argumentos soltos. Veja: argos help init",

	"flag provided but not defined: %s": "essa opção não existe: %s",

	"invalid project configuration; run argos project validate": "configuração do projeto inválida; rode argos project validate",

	"choose a project outside your home directory root. For account hooks: argos user": "escolha um projeto fora da raiz da sua pasta pessoal. Para os hooks da conta: argos user",

	"no project argos.toml; run argos project setup first": "o projeto não tem argos.toml; rode antes argos project setup",

	"%v. Did you mean: %s": "%v. Você quis dizer: %s",

	// The panel of argos without a command.
	"Project: %s": "Projeto: %s",

	"Rules: %d Git checks": "Regras: %d conferências do Git",

	"Rules: none yet": "Regras: nenhuma ainda",

	"Rules: argos.toml has an error": "Regras: o argos.toml tem um erro",

	"Git hooks: on": "Hooks do Git: ligados",

	"Git hooks: not all installed": "Hooks do Git: falta instalar",

	"Git hooks: cannot be inspected": "Hooks do Git: não deu para ler",

	"Agents: %s": "Agentes: %s",

	"Agents: none connected": "Agentes: nenhum conectado",

	"Disk: not monitored": "Disco: sem monitoramento",

	"Disk: argos.toml has an error": "Disco: o argos.toml do monitoramento tem um erro",

	"Disk: %v": "Disco: %v",

	"Next: %s": "Próximo passo: %s",

	"See also: %s": "Veja também: %s",
}
