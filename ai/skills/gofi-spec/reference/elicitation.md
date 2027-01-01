# Processo de elicitação

## Processo de Elicitação

> Duas leis valem em todos os modos:
>
> 1. **Derive antes de perguntar.** O que uma fonte da tabela abaixo responde é
>    fato: registre com a fonte, não pergunte. Uma pergunta é uma decisão que
>    nenhuma responde **e** que muda a mudança.
> 2. **Uma parada só.** Junte as decisões em aberto de todas as fases, cada uma
>    com as opções, a recomendada e o porquê, e faça-as de uma vez (Fase 5).
>    Só volte a perguntar se uma resposta abrir uma decisão nova.

### De onde se deriva

| Fonte | Responde |
|---|---|
| O pedido | o que muda e por quê; qualquer decisão que a pessoa já disse |
| PRD (`prd/INDEX.md`) | problema, personas, escopo dentro e fora, jornadas, restrições; as dúvidas da §7 são as que restam |
| `.gofi.yaml` | linguagem, `project.path`, framework, design system e pasta de cada superfície |
| `.claude/memory/project.md` | serviços (módulo, caminho, porta, banco), princípios e convenções |
| `.claude/memory/contexts/{contexto}.md` | fase, handoff do `gofi-pd`, decisões anteriores |
| `gofi show ctx:{contexto}` e o grafo | o que já existe: pacotes, tabelas, rotas, telas, vizinhos, middleware de auth, cache e mensageria em uso |
| Spec viva e `gofi change list` | requisitos e termos em vigor; mudança aberta que conflita |
| Um contexto vizinho já entregue | o jeito da casa: prefixo de rotas, papéis, multi-tenant, paginação, estilo de evento |
| `.claude/sdk/<lang>/` e `.claude/expertise/` | tudo que é padrão técnico: nomes, IDs, migração, isolamento, TTLs, variáveis `DATABASE_*`, `CACHE_*`, `MESSAGING_*`, `OTEL_*`, `JWT_*`, `OAUTH_GOOGLE_*` |

O que o SDK decide **nunca** é pergunta. Fontes que se contradizem: isso é
pergunta, com as duas.

### O que cada fase alimenta

| Fase | Alimenta |
|---|---|
| 1 — Identificação | a proposta (contextos, impacto) e o design §Abordagem |
| 2 — Modelagem DDD | requisitos e cenários (invariante → NÃO DEVE); entidades → design §Modelo de dados |
| 3 — Operações e API | requisitos (cada capacidade, com cenários) e design §Contratos |
| 3b — Interface | `superficies` da proposta, cenários de tela e design §Interface |
| 4 — Arquitetura e infraestrutura | design (cache, mensageria, perfil de acesso, auth, env) |
| 5 — Decisões e confirmação | a única parada, antes de escrever |
| 6 — Escrita | `gofi change new` + `reference/change-writing.md` |

### Fase 1 — Identificação do serviço (sempre primeiro)

Onde o contexto vive: serviço e módulo, novo ou existente, caminho, porta,
banco, prefixo e grupos de rotas, outros contextos do mesmo serviço, bootstrap
e middleware de auth já ligados. Quase tudo sai de `project.md`, do
`.gofi.yaml` e do grafo. **Costuma restar:** em que serviço nasce um contexto
novo, quando há mais de um que serve; porta e banco de um serviço novo.

### Fase 2 — Modelagem DDD do domínio

Guia: `.claude/expertise/ddd-architecture/ddd-principles.md`.

- **Identidade:** nome do contexto em inglês, singular; termos do domínio em pt.
- **Agregado:** raiz, filhas e value objects; atributos da raiz com tipo,
  obrigatoriedade e validação; relação com outros contextos (FK e cardinalidade).
  Value object em colunas ou em JSON → `.claude/sdk/<lang>/knowledge/value-objects.md`.
- **Eventos de domínio:** o que acontece de relevante, e quem mais precisa saber.
- **Invariantes:** o que **nunca** pode acontecer; o ciclo de vida completo,
  quando há estados.

**Costuma restar:** limites e exceções de regra, transições proibidas, o que
acontece com os dependentes quando a raiz some.

### Fase 3 — Operações e API

- **Operações:** CRUD e especiais (aprovar, cancelar, exportar), e quem pode
  cada uma: autenticado, papel, dono, admin.
- **Toda listagem é marcada** simples (limitada por natureza; a API não expõe
  `page`/`limit`) ou paginada (ordenação e limite default, filtros aceitos) →
  `.claude/sdk/<lang>/knowledge/pagination.md`.
- **Filtro** estático ou dinâmico (`/schemas` + `/query`, sempre paginado). No
  dinâmico, cada campo tem nome de API, coluna, label, tipo, operadores e se
  ordena; um campo de escolha diz se é múltipla ou única (decisão de produto) e
  de onde vêm os valores → `reference/spec-filters-sync.md`.

**Costuma restar:** quem pode o quê, e a escolha única ou múltipla de um filtro.

### Fase 3b — Interface (mudança que toca `web` ou `mobile`)

Pule numa mudança só de backend. O que as jornadas do PRD, o design system do
`.gofi.yaml` e as telas que já existem (`gofi show ctx:{contexto}`) respondem
não se pergunta.

- **Superfícies:** cada requisito é visto numa tela, servido pela API, ou os
  dois? É o `superficies` da proposta — num projeto com tela e mais
  outra superfície de código, a mudança não é aprovada sem ele.
- **Telas e rotas:** quais nascem e quais mudam; por onde a pessoa chega e
  por onde sai.
- **Estados de cada tela:** o que mostra vazia, carregando, em erro e em
  sucesso; o que uma permissão esconde ou desabilita.
- **Componentes:** os do design system que a tela usa. Um componente novo é
  decisão, com o porquê.
- **Dados:** a operação da Fase 3 que cada tela consome. Tela que pede um dado
  que nenhuma operação serve é uma operação que falta. Diga a operação de
  **toda** tela: é o que deixa o loop escrever a tela e a API ao mesmo tempo.
- **Cenários de tela:** o ENTÃO diz o que a pessoa vê — é o que o teste da
  tela confere.

### Fase 4 — Arquitetura e infraestrutura

Percorra só o que a mudança tem. O que o design declara em cada tema, e a regra
inteira, está em `reference/spec-writing-rules.md`; aqui, a decisão de cada um.

| Tema | A decisão que pode restar |
|---|---|
| Cache | que leitura, quão velha pode ficar; o que nunca se cacheia (sensível, tempo real) |
| Mensageria | que fato se publica e quem consome; direção de cada evento |
| Job periódico | intervalo ou horário fixo; a hora e o **fuso de negócio** |
| Compilado denormalizado | o que conta em cada métrica, a base da %, a janela — é negócio: se o PRD e o legado divergem, pergunte |
| Perfil de acesso | o volume de escrita e as buscas de cada tabela, quando o uso não o diz; worker que varre por uma coluna |
| Escrita em várias tabelas | se há carga em massa; invariante entre linhas que UNIQUE e CHECK não cobrem |
| Padrões | saga, idempotência, outbox, event sourcing, CQRS: só quando o contexto indicar → `.claude/expertise/architecture-patterns/PACK.md` |
| Segurança | rate limit, auditoria de operação, encriptação em repouso |
| Variáveis | só a que está fora do padrão do SDK (ex.: `STRIPE_API_KEY`) |
| Auth (login ou sessão) | cookie HTTP-only; IDP além do Google; multi-tenant (subdomínio, header, claim, campo); papéis e permissões; revogação do refresh token; recuperação de senha. TTL, secret e issuer são do SDK |

### Fase 5 — Decisões em aberto e confirmação do modelo

A única parada (invocado direto). Mande o resumo do que entendeu **com** as
decisões em aberto, e escreva depois da resposta:

```
### O que já está respondido
**Serviço:** {nome} — {caminho} · {banco} · prefixo {/api/v1} · {novo | existe}
**Contexto:** {nome em inglês} — tabela `{singular}` · termos: {principais}
**Entidade:** {raiz} — {campo: tipo, obrigatório, validação; …} · VOs: {lista}
**Endpoints:** {método path — acesso; …}
**Telas:** {tela — rota — estados — operação, ou "nenhuma"} · **Superfícies:** {backend, web, mobile}
**Requisitos:** {REQ-NN — título — cenário principal; …}
**Arquitetura:** {cache · mensageria · filtro · padrões · variáveis · segurança}
(a fonte de cada item que a pessoa não disse)

### O que só você decide
1. {decisão} — {opção A} | {opção B}. Recomendo {A}, porque {…}.

Responda pelos números, ou "ok" para as recomendadas, e corrija o que estiver errado acima.
```

Sem decisão em aberto, o resumo ainda vai: a pessoa confirma ou corrige.

### Fase 6 — Escrita da mudança

Com o modelo confirmado, crie a mudança — `gofi change new <id> --context
<ctx>... --surface <superfície>...` — e preencha a proposta, um delta por contexto e o design pelo
template do pack, seguindo `reference/change-writing.md`. Feche com
`gofi spec check <id>` em zero erros.
