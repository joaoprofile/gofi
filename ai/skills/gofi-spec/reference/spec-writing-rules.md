# Regras de conteúdo do design

## Regras de conteúdo do design

> O que o **design da mudança** tem de dizer, por tema, e onde está a regra
> inteira. Abra só o arquivo do tema que a mudança toca, na seção — a regra
> mora lá, e quem implementa lê o mesmo texto. Requisitos e cenários:
> `reference/change-writing.md`. `sdk/` é `.claude/sdk/<lang>/knowledge/`, e
> `expertise/` é `.claude/expertise/`. Pack sem o arquivo citado: vale a coluna
> do meio, e `layers.md`, `structure.md` e `absolute-rules.md` do pack.

### Toda mudança com backend

| Tema | O design diz | Regra inteira |
|---|---|---|
| Nomes | tabela no singular, snake_case, em inglês, nunca plural; erro `Err{Contexto}{Ação}`; path em inglês | `sdk/naming.md` |
| Campos | tipo da linguagem-alvo, obrigatoriedade e validação de cada um; transições, quando há status | template do design |
| Migração | par `{N}_{nome}.up.sql` e `.down.sql`, nunca `.sql` sem direção, que a ferramenta ignora em silêncio; UNIQUE com nome, `uq_<tabela>_<campos>` | `sdk/migrations.md` |
| IDs | `tenant` e `user`, e as FKs para eles, são UUID v7 gerado na aplicação, sem DEFAULT no banco; as outras entidades, sequencial. Não é pergunta da elicitação | `expertise/ddd-architecture/id-types.md` |
| Perfil de acesso | por tabela: `append-only`, `hot UPDATE`, `hot DELETE+INSERT` ou `cold`; filtros e ordenações previstos | `sdk/postgres-index-strategy.md` |
| Respostas HTTP | o status de cada caso da operação (200, 201, 204, 400, 401, 403, 404, 409, 500) | template do design §Contratos |
| Create | por padrão confirma: 201 sem corpo. "Create retorna recurso" só quando o cliente, um evento ou uma FK usa o que o banco gerou | `sdk/persistence-rules.md` §Insert simples |
| Listagem | simples ou paginada; comportamento exato de cada filtro | `sdk/pagination.md` |
| Contrato do repository | toda operação que toca o banco é método da interface; helper privado é da implementação e não aparece | `sdk/repository-aggregate-pattern.md` |
| Arquivos | os que nascem ou mudam, com os de teste | `sdk/structure.md` |
| Fluxo | diagrama em PlantUML; nunca Mermaid, ASCII ou imagem | `expertise/diagramming/conventions.md` |

### Só quando a mudança tem

| Tema | O design diz | Regra inteira |
|---|---|---|
| Dinheiro, moeda, país | usa o pacote canônico do projeto, sem mapa nem parse próprio; `currencyCode` e `countryCode` nos contratos; se a moeda é conhecida no parse | `sdk/shared-packages-rules.md`, `sdk/naming.md` §Códigos de moeda |
| Escrita em várias tabelas | os métodos de agregado do repository; `CreateAggregatesBulk` só com carga em massa declarada; isolamento só quando mais forte que o padrão, com o requisito que o pede | `sdk/repository-aggregate-pattern.md` |
| Filtro dinâmico | a tabela do mapping e as constantes de enum; nenhum endpoint `/status` | `reference/spec-filters-sync.md`, `sdk/dynamic-filter.md` §Spec, `sdk/lookup-endpoints.md` |
| Cache | o que é cacheado, a invalidação, e se a leitura é de uma query ou composta | `sdk/cache-layer.md` |
| CRUD com auth no mesmo contexto | dois arquivos de service, uma interface só | `sdk/structure.md` §Split de service |
| Use case | `{workflow}_application.go` e `{Workflow}Application`, nunca `use_case` | `sdk/application-bridge-rules.md` |
| Decider e executor | **duas** bridges: a de decisão, pura e sem I/O, e a de execução, com retry | `expertise/event-driven/executor-pattern.md` |
| Motor de decisão sobre 3 ou mais tabelas | o `Loader` e o seu contrato, no lugar de vários repositories | `sdk/loader-pattern.md` |
| Job periódico | intervalo ou horário fixo, com fuso de negócio; o processor mora no domínio, o binário só liga | `sdk/events-scheduling-rules.md`, `sdk/worker-bootstrap.md` |
| Consumer | tópico, consumer group; concorrência só quando é do domínio | `sdk/consumer-bootstrap.md` |
| Type novo no envelope de eventos | substantivo para dado que chega, gerúndio para comando que sai; os dois sentidos, dois types | `expertise/event-driven/kafka-type-naming.md` |
| Compilado denormalizado | semântica de cada métrica, janela, tabela e quem é o único escritor das colunas | `expertise/ddd-architecture/application-vs-domain-service.md` §Recompute |
| Variável de ambiente fora do padrão do SDK | nome e para quê | `sdk/env-vars-standard.md` |

### Serviço e binário

O manifesto (nome, módulo, caminho, porta, banco) é do **serviço**: mora na
tabela Serviços de `.claude/memory/project.md`, uma linha por serviço, e o
design só o cita em §Abordagem. Os paths (`pathService`, `pathCmd`,
`pathContext`) são os de `sdk/structure.md`: `pathService` é o `project.path`
do `.gofi.yaml`, e nem ele nem o nome do binário entram no import. O design não
lista os arquivos de bootstrap: diz que o contexto envolve auth ou IAM, e o
`gofi-eng` decide o split (`sdk/service-bootstrap.md`).

### Seção antiga, lugar novo

Alguns arquivos do SDK e da expertise citam as seções do sdd (formato 2):

| sdd | formato 3 |
|---|---|
| §0 Manifesto | tabela Serviços de `project.md` |
| §0.1 Decisões, §2 Diagrama, §8 Estrutura | design §Abordagem |
| §3 Modelo de dados | design §Modelo de dados |
| §4 Operações | requisitos (o quê) + design §Contratos (rota, request, respostas) |
| §5 Regras de negócio (RN) | requisitos NÃO DEVE, com cenários |
| §6 Validações, §7 Erros | design §Contratos e §Erros |
| §9 ADR | design §Decisões |
