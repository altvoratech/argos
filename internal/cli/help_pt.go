package cli

// usagePortuguese lists the same commands as usage, in the same order.
const usagePortuguese = `Argos — uma CLI independente para o Git e os agentes de código.
O Argos faz valer as regras do seu projeto. Ele não é um agente.

Sem comando, argos mostra o que está ligado e o próximo passo.

Comece pelo escopo:
  argos project         Este projeto: regras, skills, hooks e próximos passos.
  argos project rules   Sugere regras que faltam no projeto (só lê).
  argos project update  Revisa regras e skills que mudaram e atualiza os guias.
  argos user            Esta conta: mostra os hooks de todos os projetos.
  argos user update     Atualiza só os hooks da conta. Não mexe em projetos.

Projeto novo? Rode argos project setup. Antes do commit: argos project verify.

Uso: argos <comando> [opções]

  init              Cria a configuração (--user para monitorar a máquina).
  setup [seção]     Guia você por skills, Souei, agentes, hooks do Git e CI.
  help config       Mostra regras de exemplo, sem criar arquivos.
  skill             Gera a skill do Argos ou lista as skills do projeto.
  docs              Examina documentação, mudanças e contexto desatualizado.
  update [--user]   Mostra e aplica atualizações das integrações instaladas.
  help [comando]    Explica um comando ou uma ação de skill, sem rodar nada.
  validate          Confere a configuração e as variáveis que ela usa.
  doctor            Confere a instalação e os requisitos, sem gravar nada.
  verify [regra...] Confere o que vai entrar no commit ou no push: segredos e
                    as regras do projeto. Para hooks do Git e CI.
  impact [arquivo...] Mostra quais páginas e áreas uma mudança afeta, com o Souei.

Antes que um agente aja, depois de conectado:
  setup --user      Liga os hooks dos agentes em todos os projetos desta conta.
  connect AGENTE    Conecta claude, omp, pi, antigravity ou opencode aqui.
  uninstall         Remove os hooks dos agentes, não a CLI. Escolha um escopo.
  allow [regra]     Deixa os agentes criarem arquivos em uma pasta protegida por
                    um tempo.
  readonly on|off   Fecha o projeto para mudanças feitas por agentes.
  guard             Responde ao agente. Quem roda são os agentes conectados.

Você decide as regras do projeto. O guia é opcional e não dá permissões.
Só os hooks que você instala podem parar um commit, um push ou um agente.

Outras ferramentas: monitoramento e análise de sessões (já funcionam)
  check [nome...]   Mede uma vez e sai com 0 ok, 1 aviso, 2 crítico, 3 desconhecido.
  watch [nome...]   Continua medindo e avisa quando algo começa, piora ou termina.
  episodes          Mostra problemas passados: duração, quem gravava, o que voltou.
  context [sessão]  Mede o que encheu a janela de contexto de um agente.
  requests [palavra...] Lista o que você pediu aos agentes neste projeto.
  judge [sessão]    Pergunta a outro modelo se um agente fez o que você pediu.

Ajuda: argos help verify  |  argos setup --help  |  argos help skill list
Versão: argos --version
Idioma: ARGOS_LANG=pt ou ARGOS_LANG=en. A ajuda de cada comando ainda é em inglês.`
